package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// Custody transfer: private terms, state-based endorsement, propose/accept/cancel.

func transientTerms(ctx contractapi.TransactionContextInterface) ([]byte, *Terms, error) {
	tm, err := ctx.GetStub().GetTransient()
	if err != nil {
		return nil, nil, err
	}
	raw, ok := tm["terms"]
	if !ok {
		return nil, nil, errors.New(`commercial terms must be passed as transient data under key "terms"`)
	}
	var t Terms
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, nil, fmt.Errorf("invalid terms: %w", err)
	}
	if t.Price < 0 || t.Currency == "" {
		return nil, nil, errors.New("terms need a non-negative price and a currency")
	}
	canonical, err := json.Marshal(t) // canonical form, so both parties hash the same bytes
	return canonical, &t, err
}

func sha256hex(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// ProposeTransfer starts a custody transfer. The current owner records the commercial terms in
// the pair's private collection (only their hash is public) and from now on the batch can
// only change with endorsement by BOTH owner and receiver.
func (s *SupplyChainContract) ProposeTransfer(ctx contractapi.TransactionContextInterface, id, to string) (*Batch, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.getBatch(ctx, id)
	if err != nil {
		return nil, err
	}
	if b.Owner != c.MSP {
		return nil, fmt.Errorf("access denied: only the owner (%s) can transfer batch %s", b.Owner, id)
	}
	if b.Status != StatusActive {
		return nil, fmt.Errorf("batch %s is %s", id, b.Status)
	}
	if to == c.MSP || to == "" {
		return nil, errors.New("invalid receiver")
	}
	if recalled, err := s.isRecalled(ctx, b, 0); err != nil || recalled {
		return nil, fmt.Errorf("batch %s (or a batch it derives from) is under recall and cannot be transferred", id)
	}
	canonical, _, err := transientTerms(ctx)
	if err != nil {
		return nil, err
	}
	coll := termsCollection(c.MSP, to)
	if err := ctx.GetStub().PutPrivateData(coll, termsKey(id), canonical); err != nil {
		return nil, fmt.Errorf("store terms in %s: %w", coll, err)
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	b.Pending = &PendingTransfer{To: to, TermsHash: sha256hex(canonical), Collection: coll, ProposedAt: now}
	b.Status = StatusInTransfer
	if err := s.saveBatch(ctx, b); err != nil {
		return nil, err
	}
	if err := setOwnerPolicy(ctx, id, c.MSP, to); err != nil {
		return nil, err
	}
	return b, emit(ctx, "TransferProposed", map[string]string{"batch": id, "from": c.MSP, "to": to, "termsHash": b.Pending.TermsHash})
}

// AcceptTransfer completes a transfer. The receiver must present the same terms (their hash
// must match), and the transaction needs endorsement by both owner and receiver.
func (s *SupplyChainContract) AcceptTransfer(ctx contractapi.TransactionContextInterface, id string) (*Batch, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.getBatch(ctx, id)
	if err != nil {
		return nil, err
	}
	if b.Pending == nil || b.Pending.To != c.MSP {
		return nil, fmt.Errorf("batch %s has no transfer pending to %s", id, c.MSP)
	}
	canonical, _, err := transientTerms(ctx)
	if err != nil {
		return nil, err
	}
	if sha256hex(canonical) != b.Pending.TermsHash {
		return nil, errors.New("terms do not match the terms proposed by the owner")
	}
	onChain, err := ctx.GetStub().GetPrivateDataHash(b.Pending.Collection, termsKey(id))
	if err != nil {
		return nil, err
	}
	if hex.EncodeToString(onChain) != b.Pending.TermsHash {
		return nil, errors.New("private terms on the ledger do not match the agreed hash")
	}
	// Both endorsing peers (owner and receiver) store the terms in their private store.
	if err := ctx.GetStub().PutPrivateData(b.Pending.Collection, termsKey(id), canonical); err != nil {
		return nil, err
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	rec := CustodyRecord{DocType: docCustody, BatchID: id, From: b.Owner, To: c.MSP, TermsHash: b.Pending.TermsHash,
		Collection: b.Pending.Collection, At: now, TxID: ctx.GetStub().GetTxID()}
	if err := put(ctx, eventKey("CUSTODY", id, rec.TxID), rec); err != nil {
		return nil, err
	}
	b.Owner, b.Status, b.Pending = c.MSP, StatusActive, nil
	if err := s.saveBatch(ctx, b); err != nil {
		return nil, err
	}
	if err := setOwnerPolicy(ctx, id, c.MSP); err != nil {
		return nil, err
	}
	return b, emit(ctx, "CustodyTransferred", rec)
}

// CancelTransfer withdraws a pending transfer (owner). Needs both parties' endorsement, like
// any change while the transfer is pending.
func (s *SupplyChainContract) CancelTransfer(ctx contractapi.TransactionContextInterface, id string) (*Batch, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.getBatch(ctx, id)
	if err != nil {
		return nil, err
	}
	if b.Owner != c.MSP || b.Pending == nil {
		return nil, fmt.Errorf("no transfer of %s pending by %s", id, c.MSP)
	}
	b.Pending, b.Status = nil, StatusActive
	if err := s.saveBatch(ctx, b); err != nil {
		return nil, err
	}
	if err := setOwnerPolicy(ctx, id, c.MSP); err != nil {
		return nil, err
	}
	return b, emit(ctx, "TransferCancelled", map[string]string{"batch": id})
}

// GetTerms returns the private terms agreed between partyA and partyB for a batch. Access is
// enforced by Fabric itself: the pair's collection is memberOnlyRead, so the peer refuses the
// read for any identity outside the two trading partners, and non-member peers never even
// receive the data.
func (s *SupplyChainContract) GetTerms(ctx contractapi.TransactionContextInterface, id, partyA, partyB string) (*Terms, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	data, err := ctx.GetStub().GetPrivateData(termsCollection(partyA, partyB), termsKey(id))
	if err != nil {
		return nil, fmt.Errorf("terms not available to %s: %w", c.MSP, err)
	}
	if data == nil {
		return nil, fmt.Errorf("no terms between %s and %s for batch %s", partyA, partyB, id)
	}
	var t Terms
	return &t, json.Unmarshal(data, &t)
}
