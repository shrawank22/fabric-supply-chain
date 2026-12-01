package main

import (
	"encoding/json"
	"errors"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// Recalls and the recall check over a batch and its ancestors.

func (s *SupplyChainContract) setRecall(ctx contractapi.TransactionContextInterface, gtin, lot, reason string, active bool) (*Recall, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.require(RegulatorMSP, RoleRecallOfficer); err != nil {
		return nil, err
	}
	if !gtinRE.MatchString(gtin) || !idRE.MatchString(lot) {
		return nil, errors.New("invalid GTIN or lot")
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	r := &Recall{DocType: docRecall, GTIN: gtin, Lot: lot, Active: active, Reason: reason, FlaggedBy: c.MSP, At: now}
	// Recall flags live in their own key (no state-based endorsement), so the regulator can
	// act without the custodian's consent.
	if err := put(ctx, recallKey(gtin, lot), r); err != nil {
		return nil, err
	}
	name := "RecallFlagged"
	if !active {
		name = "RecallCleared"
	}
	return r, emit(ctx, name, r)
}

// FlagRecall recalls a lot (Regulator recall officers only). Everything derived from the lot
// is affected through lineage.
func (s *SupplyChainContract) FlagRecall(ctx contractapi.TransactionContextInterface, gtin, lot, reason string) (*Recall, error) {
	return s.setRecall(ctx, gtin, lot, reason, true)
}

// ClearRecall lifts a recall (Regulator recall officers only).
func (s *SupplyChainContract) ClearRecall(ctx contractapi.TransactionContextInterface, gtin, lot, reason string) (*Recall, error) {
	return s.setRecall(ctx, gtin, lot, reason, false)
}

func (s *SupplyChainContract) recallOf(ctx contractapi.TransactionContextInterface, gtin, lot string) (*Recall, error) {
	data, err := ctx.GetStub().GetState(recallKey(gtin, lot))
	if err != nil || data == nil {
		return nil, err
	}
	var r Recall
	return &r, json.Unmarshal(data, &r)
}

// isRecalled reports whether a batch's lot, or the lot of any ancestor, is under recall.
func (s *SupplyChainContract) isRecalled(ctx contractapi.TransactionContextInterface, b *Batch, depth int) (bool, error) {
	if depth > 64 {
		return false, errors.New("lineage too deep")
	}
	r, err := s.recallOf(ctx, b.GTIN, b.Lot)
	if err != nil {
		return false, err
	}
	if r != nil && r.Active {
		return true, nil
	}
	for _, pid := range b.Parents {
		p, err := s.getBatch(ctx, pid)
		if err != nil {
			return false, err
		}
		if rec, err := s.isRecalled(ctx, p, depth+1); err != nil || rec {
			return rec, err
		}
	}
	return false, nil
}
