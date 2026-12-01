package main

import (
	"errors"
	"fmt"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// Batch lifecycle: create, split and merge.

// CreateBatch registers a newly produced batch. Manufacturer production staff only.
func (s *SupplyChainContract) CreateBatch(ctx contractapi.TransactionContextInterface, id, gtin, lot, product string, quantity float64, unit string) (*Batch, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.require(ManufacturerMSP, RoleProduction); err != nil {
		return nil, err
	}
	if err := validateNewBatch(id, gtin, lot, quantity); err != nil {
		return nil, err
	}
	if existing, _ := ctx.GetStub().GetState(batchKey(id)); existing != nil {
		return nil, fmt.Errorf("batch %q already exists", id)
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	b := &Batch{DocType: docBatch, ID: id, GTIN: gtin, Lot: lot, Product: product, Quantity: quantity, Unit: unit,
		Owner: c.MSP, Status: StatusActive, CreatedAt: now, UpdatedAt: now}
	if err := put(ctx, batchKey(id), b); err != nil {
		return nil, err
	}
	if err := setOwnerPolicy(ctx, id, c.MSP); err != nil {
		return nil, err
	}
	return b, emit(ctx, "BatchCreated", b)
}

// ChildSpec describes one output batch of a split.
type ChildSpec struct {
	ID       string  `json:"id"`
	Quantity float64 `json:"quantity"`
}

// SplitBatch divides a batch into child batches (same GTIN and lot) that keep a lineage link
// to the parent. Owner only.
func (s *SupplyChainContract) SplitBatch(ctx contractapi.TransactionContextInterface, parentID string, children []ChildSpec) ([]*Batch, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.getBatch(ctx, parentID)
	if err != nil {
		return nil, err
	}
	if p.Owner != c.MSP || p.Status != StatusActive {
		return nil, fmt.Errorf("access denied: only the owner (%s) can split an active batch (status %s)", p.Owner, p.Status)
	}
	if len(children) < 2 {
		return nil, errors.New("a split needs at least two children")
	}
	total := 0.0
	for _, ch := range children {
		total += ch.Quantity
	}
	if total > p.Quantity+1e-9 {
		return nil, fmt.Errorf("children total %.3f exceeds parent quantity %.3f", total, p.Quantity)
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	var out []*Batch
	for _, ch := range children {
		if err := validateNewBatch(ch.ID, p.GTIN, p.Lot, ch.Quantity); err != nil {
			return nil, err
		}
		if existing, _ := ctx.GetStub().GetState(batchKey(ch.ID)); existing != nil {
			return nil, fmt.Errorf("batch %q already exists", ch.ID)
		}
		b := &Batch{DocType: docBatch, ID: ch.ID, GTIN: p.GTIN, Lot: p.Lot, Product: p.Product, Quantity: ch.Quantity,
			Unit: p.Unit, Owner: p.Owner, Status: StatusActive, Parents: []string{p.ID}, CreatedAt: now, UpdatedAt: now}
		if err := put(ctx, batchKey(b.ID), b); err != nil {
			return nil, err
		}
		if err := setOwnerPolicy(ctx, b.ID, b.Owner); err != nil {
			return nil, err
		}
		p.Children = append(p.Children, b.ID)
		out = append(out, b)
	}
	p.Quantity -= total
	if p.Quantity <= 1e-9 {
		p.Status = StatusSplit
	}
	if err := s.saveBatch(ctx, p); err != nil {
		return nil, err
	}
	return out, emit(ctx, "BatchSplit", map[string]any{"parent": p.ID, "children": p.Children})
}

// MergeBatch combines batches of the same GTIN owned by the caller into a new batch with its
// own lot number, preserving lineage to every input.
func (s *SupplyChainContract) MergeBatch(ctx contractapi.TransactionContextInterface, newID, newLot string, parentIDs []string) (*Batch, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	if len(parentIDs) < 2 {
		return nil, errors.New("a merge needs at least two input batches")
	}
	var parents []*Batch
	total := 0.0
	for _, id := range parentIDs {
		p, err := s.getBatch(ctx, id)
		if err != nil {
			return nil, err
		}
		if p.Owner != c.MSP || p.Status != StatusActive {
			return nil, fmt.Errorf("access denied: batch %s: only its owner can merge an active batch", id)
		}
		if len(parents) > 0 && p.GTIN != parents[0].GTIN {
			return nil, errors.New("only batches of the same GTIN can be merged")
		}
		if recalled, _ := s.isRecalled(ctx, p, 0); recalled {
			return nil, fmt.Errorf("batch %s is under recall and cannot be merged", id)
		}
		parents = append(parents, p)
		total += p.Quantity
	}
	if err := validateNewBatch(newID, parents[0].GTIN, newLot, total); err != nil {
		return nil, err
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	m := &Batch{DocType: docBatch, ID: newID, GTIN: parents[0].GTIN, Lot: newLot, Product: parents[0].Product, Quantity: total,
		Unit: parents[0].Unit, Owner: c.MSP, Status: StatusActive, Parents: parentIDs, CreatedAt: now, UpdatedAt: now}
	if err := put(ctx, batchKey(newID), m); err != nil {
		return nil, err
	}
	if err := setOwnerPolicy(ctx, newID, c.MSP); err != nil {
		return nil, err
	}
	for _, p := range parents {
		p.Status = StatusMerged
		p.Children = append(p.Children, newID)
		if err := s.saveBatch(ctx, p); err != nil {
			return nil, err
		}
	}
	return m, emit(ctx, "BatchMerged", m)
}
