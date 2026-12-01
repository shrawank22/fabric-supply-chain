package main

import (
	"errors"
	"strings"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// Shipment events, inspections and anchored documents.

// RecordShipmentEvent records a logistics milestone or sensor finding. Allowed for the
// current owner and for carriers (role=carrier) of any org.
func (s *SupplyChainContract) RecordShipmentEvent(ctx contractapi.TransactionContextInterface, id, eventType, location, eventTime, dataHash, uri string) (*ShipmentEvent, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.getBatch(ctx, id)
	if err != nil {
		return nil, err
	}
	isReceiver := b.Pending != nil && b.Pending.To == c.MSP
	if b.Owner != c.MSP && !isReceiver && c.Role != RoleCarrier {
		return nil, errors.New("access denied: only the owner, the pending receiver or a carrier (role=carrier) can record shipment events")
	}
	if eventType == "" {
		return nil, errors.New("event type is required")
	}
	if dataHash != "" && !hexRE.MatchString(dataHash) {
		return nil, errors.New("dataHash must be a lowercase hex SHA-256")
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	ev := &ShipmentEvent{DocType: docShipment, BatchID: id, Type: strings.ToUpper(eventType), Location: location, EventTime: eventTime,
		DataHash: dataHash, URI: uri, RecordedBy: c.MSP, RecordedAt: now, TxID: ctx.GetStub().GetTxID()}
	if err := put(ctx, eventKey("SHIP", id, ev.TxID), ev); err != nil {
		return nil, err
	}
	return ev, emit(ctx, "ShipmentEvent", ev)
}

// RecordInspection records a quality inspection/certificate (RegulatorMSP, role=inspector).
func (s *SupplyChainContract) RecordInspection(ctx contractapi.TransactionContextInterface, id, result, certificateHash, uri, notes string) (*Inspection, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.require(RegulatorMSP, RoleInspector); err != nil {
		return nil, err
	}
	if _, err := s.getBatch(ctx, id); err != nil {
		return nil, err
	}
	result = strings.ToUpper(result)
	if result != "PASS" && result != "FAIL" {
		return nil, errors.New("result must be PASS or FAIL")
	}
	if certificateHash != "" && !hexRE.MatchString(certificateHash) {
		return nil, errors.New("certificateHash must be a lowercase hex SHA-256")
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	in := &Inspection{DocType: docInspection, BatchID: id, Result: result, CertificateHash: certificateHash, URI: uri, Notes: notes,
		Inspector: c.ID, Org: c.MSP, At: now, TxID: ctx.GetStub().GetTxID()}
	if err := put(ctx, eventKey("INSP", id, in.TxID), in); err != nil {
		return nil, err
	}
	return in, emit(ctx, "InspectionRecorded", in)
}

// AttachDocumentHash anchors an off-chain document by its SHA-256 and location. The owner or a
// regulator inspector may attach documents.
func (s *SupplyChainContract) AttachDocumentHash(ctx contractapi.TransactionContextInterface, id, kind, sha, uri string) (*Document, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.getBatch(ctx, id)
	if err != nil {
		return nil, err
	}
	if b.Owner != c.MSP && c.require(RegulatorMSP, RoleInspector) != nil {
		return nil, errors.New("access denied: only the owner or a regulator inspector can attach documents")
	}
	if !hexRE.MatchString(sha) {
		return nil, errors.New("sha256 must be a lowercase hex SHA-256")
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	d := &Document{DocType: docDocument, BatchID: id, Kind: kind, SHA256: sha, URI: uri, AddedBy: c.MSP, AddedAt: now, TxID: ctx.GetStub().GetTxID()}
	if err := put(ctx, eventKey("DOC", id, d.TxID), d); err != nil {
		return nil, err
	}
	return d, emit(ctx, "DocumentAttached", d)
}
