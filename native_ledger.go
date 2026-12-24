package extract

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"
)

const NativeBronzeVersion = "bronze.v1"
const NativeCoordinateVersion = "native-path.v1"

// NativeSource binds the exact bytes to an externally verified source scope.
type NativeSource struct {
	NetworkPassphrase string
	NetworkID         [32]byte
	ChainEpoch        string
	Sequence          uint32
	LedgerHash        xdr.Hash
	Digest            [32]byte
	Reference         string
}

type NativeLedger struct {
	Source               NativeSource
	Header               xdr.LedgerHeaderHistoryEntry
	CloseVersion         int32
	CloseExtension       *xdr.LedgerCloseMetaExt
	LiveSorobanStateSize *uint64
	Transactions         []NativeTransaction
	Operations           []NativeOperation
	Changes              []NativeLedgerEntryChange
	Events               []NativeContractEvent
	Claims               []NativeTradeClaim
	Evictions            []NativeEviction
	Restorations         []NativeLedgerEntryChange
	Upgrades             []NativeUpgrade
}

type NativeTransaction struct {
	Index        uint32
	Envelope     xdr.TransactionEnvelope
	Result       xdr.TransactionResultPair
	Meta         xdr.TransactionMeta
	FeeChanges   xdr.LedgerEntryChanges
	PostApplyFee *xdr.LedgerEntryChanges
}

type NativeOperation struct {
	TransactionIndex uint32
	Index            uint32
	Operation        xdr.Operation
	Result           *xdr.OperationResult
}

// A nil OperationIndex means the native container had no operation parent.
type NativeContractEvent struct {
	TransactionIndex uint32
	OperationIndex   *uint32
	Stream           string
	Index            uint32
	Event            xdr.ContractEvent
	Diagnostic       *xdr.DiagnosticEvent
	Stage            *xdr.TransactionEventStage
	TxSuccessful     bool
}

type NativeTradeClaim struct {
	TransactionIndex uint32
	OperationIndex   uint32
	Index            uint32
	Claim            xdr.ClaimAtom
}

type NativeEviction struct {
	Index uint32
	Key   xdr.LedgerKey
}

type NativeUpgrade struct {
	Index   uint32
	Applied bool
	Upgrade xdr.LedgerUpgrade
}

// ExtractNativeLedger extracts source occurrences in the versioned Bronze
// contract. All lists are complete on success, including those with zero rows.
// The source adapter supplies verified chain identity and the raw source digest.
func ExtractNativeLedger(ctx context.Context, source NativeSource, raw []byte) (*NativeLedger, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if source.ChainEpoch == "" || source.Reference == "" || source.Sequence == 0 ||
		source.NetworkPassphrase == "" || network.ID(source.NetworkPassphrase) != source.NetworkID {
		return nil, fmt.Errorf("invalid source identity for ledger %d", source.Sequence)
	}
	if sha256.Sum256(raw) != source.Digest {
		return nil, fmt.Errorf("source digest mismatch for ledger %d", source.Sequence)
	}
	var meta xdr.LedgerCloseMeta
	if err := meta.UnmarshalBinary(raw); err != nil {
		return nil, fmt.Errorf("decode ledger %d: %w", source.Sequence, err)
	}
	canonical, err := meta.MarshalBinary()
	if err != nil {
		return nil, fmt.Errorf("encode ledger %d: %w", source.Sequence, err)
	}
	if !bytes.Equal(canonical, raw) {
		return nil, fmt.Errorf("ledger %d does not round trip as exact XDR", source.Sequence)
	}
	header := meta.LedgerHeaderHistoryEntry()
	if uint32(header.Header.LedgerSeq) != source.Sequence || header.Hash != source.LedgerHash {
		return nil, fmt.Errorf("source identity mismatch for ledger %d", source.Sequence)
	}
	headerBytes, err := header.Header.MarshalBinary()
	if err != nil {
		return nil, fmt.Errorf("encode ledger %d header: %w", source.Sequence, err)
	}
	if sha256.Sum256(headerBytes) != header.Hash {
		return nil, fmt.Errorf("header hash mismatch for ledger %d", source.Sequence)
	}
	if meta.V == 1 && len(meta.V1.Unused) != 0 {
		return nil, fmt.Errorf("ledger %d has entries in the reserved V1 eviction collection", source.Sequence)
	}
	result := &NativeLedger{Source: source, Header: header, CloseVersion: meta.V}
	switch meta.V {
	case 1:
		result.CloseExtension = &meta.V1.Ext
		size := uint64(meta.V1.TotalByteSizeOfLiveSorobanState)
		result.LiveSorobanStateSize = &size
	case 2:
		result.CloseExtension = &meta.V2.Ext
		size := uint64(meta.V2.TotalByteSizeOfLiveSorobanState)
		result.LiveSorobanStateSize = &size
	}
	if err := result.collectTransactions(ctx, meta); err != nil {
		return nil, fmt.Errorf("ledger %d transactions: %w", source.Sequence, err)
	}
	if err := VisitNativeLedgerEntryChanges(meta, func(change NativeLedgerEntryChange) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		result.Changes = append(result.Changes, change)
		if change.Change.Restored != nil {
			result.Restorations = append(result.Restorations, change)
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("ledger %d entry changes: %w", source.Sequence, err)
	}
	keys, err := meta.EvictedLedgerKeys()
	if err != nil {
		return nil, fmt.Errorf("ledger %d evictions: %w", source.Sequence, err)
	}
	for i, key := range keys {
		result.Evictions = append(result.Evictions, NativeEviction{Index: uint32(i), Key: key})
	}
	for i, rawUpgrade := range header.Header.ScpValue.Upgrades {
		var upgrade xdr.LedgerUpgrade
		if err := upgrade.UnmarshalBinary(rawUpgrade); err != nil {
			return nil, fmt.Errorf("ledger %d SCP upgrade %d: %w", source.Sequence, i, err)
		}
		result.Upgrades = append(result.Upgrades, NativeUpgrade{Index: uint32(i), Upgrade: upgrade})
	}
	for i, upgrade := range meta.UpgradesProcessing() {
		result.Upgrades = append(result.Upgrades, NativeUpgrade{Index: uint32(i), Applied: true, Upgrade: upgrade.Upgrade})
	}
	return result, ctx.Err()
}

func (ledger *NativeLedger) collectTransactions(ctx context.Context, meta xdr.LedgerCloseMeta) error {
	input := NewLedgerInput(meta, ledger.Source.NetworkPassphrase)
	transactions, err := input.Transactions()
	if err != nil {
		return err
	}
	if len(meta.TransactionEnvelopes()) != len(transactions) {
		return fmt.Errorf("transaction envelope/result counts differ")
	}
	seen := make(map[xdr.Hash]struct{}, len(transactions))
	for i, tx := range transactions {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, duplicate := seen[tx.Hash]; duplicate {
			return fmt.Errorf("duplicate transaction hash at index %d", i)
		}
		seen[tx.Hash] = struct{}{}
		native := NativeTransaction{Index: uint32(i), Envelope: tx.Envelope, Result: tx.Result, Meta: tx.UnsafeMeta, FeeChanges: tx.FeeChanges}
		if meta.V == 2 {
			native.PostApplyFee = &meta.V2.TxProcessing[i].PostTxApplyFeeProcessing
		}
		ledger.Transactions = append(ledger.Transactions, native)
		if err := ledger.collectOperations(native); err != nil {
			return fmt.Errorf("transaction index %d: %w", i, err)
		}
		if err := ledger.collectEvents(native); err != nil {
			return fmt.Errorf("transaction index %d: %w", i, err)
		}
	}
	return nil
}

func (ledger *NativeLedger) collectOperations(tx NativeTransaction) error {
	operations := tx.Envelope.Operations()
	results, _ := tx.Result.OperationResults()
	if len(results) > len(operations) {
		return fmt.Errorf("more operation results than declared operations")
	}
	for i, operation := range operations {
		op := NativeOperation{TransactionIndex: tx.Index, Index: uint32(i), Operation: operation}
		if i < len(results) {
			op.Result = &results[i]
			if inner, ok := op.Result.GetTr(); ok && inner.Type != operation.Body.Type {
				return fmt.Errorf("operation %d result discriminant does not match declaration", i)
			}
			for j, claim := range nativeTradeClaims(results[i]) {
				ledger.Claims = append(ledger.Claims, NativeTradeClaim{
					TransactionIndex: tx.Index, OperationIndex: uint32(i), Index: uint32(j), Claim: claim,
				})
			}
		}
		ledger.Operations = append(ledger.Operations, op)
	}
	return nil
}

func nativeTradeClaims(result xdr.OperationResult) []xdr.ClaimAtom {
	if tr, ok := result.GetTr(); ok {
		switch tr.Type {
		case xdr.OperationTypePathPaymentStrictReceive:
			if success, ok := tr.MustPathPaymentStrictReceiveResult().GetSuccess(); ok {
				return success.Offers
			}
		case xdr.OperationTypePathPaymentStrictSend:
			if success, ok := tr.MustPathPaymentStrictSendResult().GetSuccess(); ok {
				return success.Offers
			}
		default:
			return offerClaimsFromResult(result)
		}
	}
	return nil
}

func (ledger *NativeLedger) collectEvents(tx NativeTransaction) error {
	appendEvent := func(stream string, i int, event xdr.ContractEvent, op *uint32, diag *xdr.DiagnosticEvent, stage *xdr.TransactionEventStage) {
		ledger.Events = append(ledger.Events, NativeContractEvent{
			TransactionIndex: tx.Index, Index: uint32(i), OperationIndex: op,
			Stream: stream, Event: event, Diagnostic: diag, Stage: stage, TxSuccessful: tx.Result.Successful(),
		})
	}
	switch tx.Meta.V {
	case 3:
		if meta := tx.Meta.V3.SorobanMeta; meta != nil {
			for i, event := range meta.Events {
				appendEvent("soroban_v3_events", i, event, nil, nil, nil)
			}
			for i, diag := range meta.DiagnosticEvents {
				appendEvent("soroban_v3_diagnostics", i, diag.Event, nil, &diag, nil)
			}
		}
	case 4:
		if len(tx.Meta.V4.Operations) > len(tx.Envelope.Operations()) {
			return fmt.Errorf("more operation metadata entries than declared operations")
		}
		for j, op := range tx.Meta.V4.Operations {
			opIndex := uint32(j)
			for i, event := range op.Events {
				appendEvent("operation_v4_events", i, event, &opIndex, nil, nil)
			}
		}
		for i, event := range tx.Meta.V4.Events {
			appendEvent("transaction_v4_events", i, event.Event, nil, nil, &event.Stage)
		}
		for i, diag := range tx.Meta.V4.DiagnosticEvents {
			appendEvent("transaction_v4_diagnostics", i, diag.Event, nil, &diag, nil)
		}
	}
	return nil
}
