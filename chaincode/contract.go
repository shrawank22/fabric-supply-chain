package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/hyperledger/fabric-chaincode-go/v2/pkg/statebased"
	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// SupplyChainContract implements batch traceability with custody transfers, lineage, private
// commercial terms, inspections, off-chain document anchoring and recalls.
type SupplyChainContract struct {
	contractapi.Contract
}

var (
	gtinRE = regexp.MustCompile(`^\d{8}$|^\d{12,14}$`) // GTIN-8/12/13/14
	idRE   = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)
	hexRE  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Keys and shared helpers.

func batchKey(id string) string             { return "BATCH_" + id }
func recallKey(gtin, lot string) string     { return "RECALL_" + gtin + "|" + lot }
func termsKey(id string) string             { return "TERMS_" + id }
func eventKey(prefix, id, tx string) string { return prefix + "_" + id + "_" + tx }

// termsCollection returns the private data collection shared by exactly two trading
// partners (collections are defined pairwise in collections_config.json).
func termsCollection(a, b string) string {
	pair := []string{a, b}
	sort.Strings(pair)
	return "terms" + strings.TrimSuffix(pair[0], "MSP") + strings.TrimSuffix(pair[1], "MSP")
}

func txTime(ctx contractapi.TransactionContextInterface) (string, error) {
	ts, err := ctx.GetStub().GetTxTimestamp()
	if err != nil {
		return "", err
	}
	return ts.AsTime().UTC().Format(time.RFC3339), nil
}

func put(ctx contractapi.TransactionContextInterface, key string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return ctx.GetStub().PutState(key, data)
}

func emit(ctx contractapi.TransactionContextInterface, name string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return ctx.GetStub().SetEvent(name, data)
}

// setOwnerPolicy sets the batch key's state-based endorsement policy: changes to the batch
// require endorsement by ALL listed orgs' peers, in addition to the chaincode policy.
func setOwnerPolicy(ctx contractapi.TransactionContextInterface, id string, msps ...string) error {
	ep, err := statebased.NewStateEP(nil)
	if err != nil {
		return err
	}
	if err := ep.AddOrgs(statebased.RoleTypePeer, msps...); err != nil {
		return err
	}
	pol, err := ep.Policy()
	if err != nil {
		return err
	}
	return ctx.GetStub().SetStateValidationParameter(batchKey(id), pol)
}

func (s *SupplyChainContract) getBatch(ctx contractapi.TransactionContextInterface, id string) (*Batch, error) {
	data, err := ctx.GetStub().GetState(batchKey(id))
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, fmt.Errorf("batch %q does not exist", id)
	}
	var b Batch
	return &b, json.Unmarshal(data, &b)
}

func (s *SupplyChainContract) saveBatch(ctx contractapi.TransactionContextInterface, b *Batch) error {
	now, err := txTime(ctx)
	if err != nil {
		return err
	}
	b.UpdatedAt = now
	return put(ctx, batchKey(b.ID), b)
}

func validateNewBatch(id, gtin, lot string, quantity float64) error {
	switch {
	case !idRE.MatchString(id):
		return fmt.Errorf("invalid batch id %q", id)
	case !gtinRE.MatchString(gtin):
		return fmt.Errorf("invalid GTIN %q (8, 12, 13 or 14 digits)", gtin)
	case !idRE.MatchString(lot):
		return fmt.Errorf("invalid lot %q", lot)
	case quantity <= 0:
		return errors.New("quantity must be positive")
	}
	return nil
}
