package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// Read-only queries: batches, provenance, recall impact, public lot trace.

func query[T any](ctx contractapi.TransactionContextInterface, selector map[string]any) ([]T, error) {
	q, err := json.Marshal(map[string]any{"selector": selector})
	if err != nil {
		return nil, err
	}
	it, err := ctx.GetStub().GetQueryResult(string(q))
	if err != nil {
		return nil, err
	}
	defer func() { _ = it.Close() }()
	out := []T{}
	for it.HasNext() {
		kv, err := it.Next()
		if err != nil {
			return nil, err
		}
		var v T
		if err := json.Unmarshal(kv.Value, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// ReadBatch returns a batch.
func (s *SupplyChainContract) ReadBatch(ctx contractapi.TransactionContextInterface, id string) (*Batch, error) {
	return s.getBatch(ctx, id)
}

// QueryByLot returns all batches of a GTIN + lot (CouchDB index indexLot).
func (s *SupplyChainContract) QueryByLot(ctx contractapi.TransactionContextInterface, gtin, lot string) ([]Batch, error) {
	return query[Batch](ctx, map[string]any{"docType": docBatch, "gtin": gtin, "lot": lot})
}

// QueryByOwner returns the batches held by an org (CouchDB index indexOwner).
func (s *SupplyChainContract) QueryByOwner(ctx contractapi.TransactionContextInterface, owner string) ([]Batch, error) {
	return query[Batch](ctx, map[string]any{"docType": docBatch, "owner": owner})
}

// QueryByStatus returns batches in a status (CouchDB index indexStatus).
func (s *SupplyChainContract) QueryByStatus(ctx contractapi.TransactionContextInterface, status string) ([]Batch, error) {
	return query[Batch](ctx, map[string]any{"docType": docBatch, "status": status})
}

// GetProvenance returns the full story of a batch: its ledger history, custody records,
// shipment events, inspections, anchored documents, recall status and its ancestors.
func (s *SupplyChainContract) GetProvenance(ctx contractapi.TransactionContextInterface, id string) (*Provenance, error) {
	b, err := s.getBatch(ctx, id)
	if err != nil {
		return nil, err
	}
	p := &Provenance{Batch: b, History: []HistoryEntry{}}
	it, err := ctx.GetStub().GetHistoryForKey(batchKey(id))
	if err != nil {
		return nil, err
	}
	for it.HasNext() {
		m, err := it.Next()
		if err != nil {
			_ = it.Close()
			return nil, err
		}
		h := HistoryEntry{TxID: m.TxId, Timestamp: m.Timestamp.AsTime().UTC().Format(time.RFC3339), IsDelete: m.IsDelete}
		var v Batch
		if json.Unmarshal(m.Value, &v) == nil {
			h.Owner, h.Status = v.Owner, v.Status
		}
		p.History = append(p.History, h)
	}
	_ = it.Close()
	// Fabric returns key history newest first (exact ledger order, unlike second-resolution
	// timestamps); provenance reads oldest first.
	slices.Reverse(p.History)
	sel := func(doc string) map[string]any { return map[string]any{"docType": doc, "batchID": id} } // indexBatch
	if p.Custody, err = query[CustodyRecord](ctx, sel(docCustody)); err != nil {
		return nil, err
	}
	if p.Shipments, err = query[ShipmentEvent](ctx, sel(docShipment)); err != nil {
		return nil, err
	}
	if p.Inspections, err = query[Inspection](ctx, sel(docInspection)); err != nil {
		return nil, err
	}
	if p.Documents, err = query[Document](ctx, sel(docDocument)); err != nil {
		return nil, err
	}
	sortByTime(p)
	// Lineage walk up to the origin lots (breadth-first, each batch once).
	seen := map[string]bool{id: true}
	queue := append([]string(nil), b.Parents...)
	for len(queue) > 0 && len(seen) < 1000 {
		pid := queue[0]
		queue = queue[1:]
		if seen[pid] {
			continue
		}
		seen[pid] = true
		a, err := s.getBatch(ctx, pid)
		if err != nil {
			return nil, err
		}
		p.Ancestors = append(p.Ancestors, a)
		queue = append(queue, a.Parents...)
	}
	// One recall record per lot (a batch and its ancestors often share a lot).
	seenLots := map[string]bool{}
	for _, x := range append([]*Batch{b}, p.Ancestors...) {
		if seenLots[x.GTIN+"|"+x.Lot] {
			continue
		}
		seenLots[x.GTIN+"|"+x.Lot] = true
		if r, err := s.recallOf(ctx, x.GTIN, x.Lot); err == nil && r != nil {
			p.RecallInfo = append(p.RecallInfo, r)
			p.Recalled = p.Recalled || r.Active
		}
	}
	return p, nil
}

func sortByTime(p *Provenance) {
	sort.SliceStable(p.Custody, func(i, j int) bool { return p.Custody[i].At < p.Custody[j].At })
	// Ledger time first; events recorded in the same second fall back to the reported event time.
	sort.SliceStable(p.Shipments, func(i, j int) bool {
		a, b := p.Shipments[i], p.Shipments[j]
		if a.RecordedAt != b.RecordedAt {
			return a.RecordedAt < b.RecordedAt
		}
		return a.EventTime < b.EventTime
	})
	sort.SliceStable(p.Inspections, func(i, j int) bool { return p.Inspections[i].At < p.Inspections[j].At })
	sort.SliceStable(p.Documents, func(i, j int) bool { return p.Documents[i].AddedAt < p.Documents[j].AddedAt })
}

// GetRecallImpact returns every batch affected by recalling a lot: the lot's own batches and,
// through split/merge lineage, all batches derived from them, wherever they are now.
func (s *SupplyChainContract) GetRecallImpact(ctx contractapi.TransactionContextInterface, gtin, lot string) ([]ImpactedBatch, error) {
	roots, err := s.QueryByLot(ctx, gtin, lot)
	if err != nil {
		return nil, err
	}
	type item struct {
		id    string
		depth int
	}
	var queue []item
	for _, r := range roots {
		queue = append(queue, item{r.ID, 0})
	}
	seen := map[string]bool{}
	out := []ImpactedBatch{}
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		if seen[it.id] {
			continue
		}
		seen[it.id] = true
		b, err := s.getBatch(ctx, it.id)
		if err != nil {
			return nil, err
		}
		out = append(out, ImpactedBatch{ID: b.ID, Lot: b.Lot, Product: b.Product, Owner: b.Owner, Status: b.Status, Quantity: b.Quantity, Depth: it.depth})
		for _, c := range b.Children {
			queue = append(queue, item{c, it.depth + 1})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Depth != out[j].Depth {
			return out[i].Depth < out[j].Depth
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// TraceLot is the consumer-facing view of a lot (scanned from a GS1 Digital Link QR code):
// custody chain, shipment milestones, inspection results and recall status, without private
// terms or internal identities.
func (s *SupplyChainContract) TraceLot(ctx contractapi.TransactionContextInterface, gtin, lot string) (*LotTrace, error) {
	batches, err := s.QueryByLot(ctx, gtin, lot)
	if err != nil {
		return nil, err
	}
	if len(batches) == 0 {
		return nil, fmt.Errorf("no batches for GTIN %s lot %s", gtin, lot)
	}
	t := &LotTrace{GTIN: gtin, Lot: lot, Batches: []PublicBatch{}}
	sort.Slice(batches, func(i, j int) bool { return batches[i].ID < batches[j].ID })
	for _, b := range batches {
		p, err := s.GetProvenance(ctx, b.ID)
		if err != nil {
			return nil, err
		}
		if p.Recalled {
			t.Recalled = true
			for _, r := range p.RecallInfo {
				if r.Active {
					t.Reason = r.Reason
				}
			}
		}
		pb := PublicBatch{ID: b.ID, Product: b.Product, Status: b.Status, Shipments: p.Shipments, Inspections: []string{}}
		custodians := []string{}
		for _, h := range p.History {
			if h.Owner != "" && (len(custodians) == 0 || custodians[len(custodians)-1] != h.Owner) {
				custodians = append(custodians, h.Owner)
			}
		}
		pb.Custodians = custodians
		for _, in := range p.Inspections {
			pb.Inspections = append(pb.Inspections, fmt.Sprintf("%s by %s at %s", in.Result, in.Org, in.At))
		}
		for _, a := range p.Ancestors {
			pb.Origins = append(pb.Origins, fmt.Sprintf("%s (GTIN %s, lot %s)", a.ID, a.GTIN, a.Lot))
		}
		for i := range pb.Shipments {
			pb.Shipments[i].TxID = "" // not useful to consumers
		}
		t.Batches = append(t.Batches, pb)
	}
	return t, nil
}
