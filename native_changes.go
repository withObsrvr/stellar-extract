package extract

import (
	"fmt"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// NativeChangeScope identifies a LedgerEntryChanges collection in close metadata.
type NativeChangeScope string

const (
	NativeFeeChanges          NativeChangeScope = "fee_processing"
	NativeV1TxChanges         NativeChangeScope = "transaction_meta_v1_changes"
	NativeTxChangesBefore     NativeChangeScope = "transaction_changes_before"
	NativeOperationChanges    NativeChangeScope = "operation_changes"
	NativeTxChangesAfter      NativeChangeScope = "transaction_changes_after"
	NativePostApplyFeeChanges NativeChangeScope = "post_apply_fee_processing"
	NativeUpgradeChanges      NativeChangeScope = "upgrade_changes"
)

// NativeChangePosition identifies an occurrence within one ledger. All indexes
// are zero-based source indexes. Use only the parent indexes of the indicated
// scope: transaction and operation for operation changes, upgrade for upgrade
// changes, and transaction for all other scopes.
type NativeChangePosition struct {
	Scope            NativeChangeScope
	TransactionIndex uint32
	OperationIndex   uint32
	UpgradeIndex     uint32
	ChangeIndex      uint32
}

// NativeLedgerEntryChange keeps the original union, including state preimages
// and key-only removals. The key and change may borrow from the decoded input
// and must be treated as read-only.
type NativeLedgerEntryChange struct {
	Position NativeChangePosition
	Key      xdr.LedgerKey
	Change   xdr.LedgerEntryChange
}

// VisitNativeLedgerEntryChanges visits native change occurrences directly from
// decoded close metadata. The visitor order groups source collections and
// carries no effective mutation-order guarantee. Callers must discard partial
// outputs if visitation fails.
func VisitNativeLedgerEntryChanges(lcm xdr.LedgerCloseMeta, visit func(NativeLedgerEntryChange) error) error {
	var legacy []xdr.TransactionResultMeta
	var modern []xdr.TransactionResultMetaV1
	var upgrades []xdr.UpgradeEntryMeta
	switch lcm.V {
	case 0:
		if lcm.V0 == nil {
			return fmt.Errorf("missing close metadata V0 payload")
		}
		legacy, upgrades = lcm.V0.TxProcessing, lcm.V0.UpgradesProcessing
	case 1:
		if lcm.V1 == nil {
			return fmt.Errorf("missing close metadata V1 payload")
		}
		legacy, upgrades = lcm.V1.TxProcessing, lcm.V1.UpgradesProcessing
	case 2:
		if lcm.V2 == nil {
			return fmt.Errorf("missing close metadata V2 payload")
		}
		modern, upgrades = lcm.V2.TxProcessing, lcm.V2.UpgradesProcessing
	default:
		return fmt.Errorf("unsupported close metadata version %d", lcm.V)
	}

	walk := func(position NativeChangePosition, changes xdr.LedgerEntryChanges) error {
		for i, change := range changes {
			position.ChangeIndex = uint32(i)
			key, err := nativeChangeKey(change)
			if err != nil {
				return fmt.Errorf("read native change %+v: %w", position, err)
			}
			if err := visit(NativeLedgerEntryChange{Position: position, Key: key, Change: change}); err != nil {
				return fmt.Errorf("visit native change %+v: %w", position, err)
			}
		}
		return nil
	}

	for i, tx := range legacy {
		if err := walk(NativeChangePosition{Scope: NativeFeeChanges, TransactionIndex: uint32(i)}, tx.FeeProcessing); err != nil {
			return err
		}
		if err := visitNativeTransactionChanges(tx.TxApplyProcessing, uint32(i), walk); err != nil {
			return err
		}
	}
	for i, tx := range modern {
		if err := walk(NativeChangePosition{Scope: NativeFeeChanges, TransactionIndex: uint32(i)}, tx.FeeProcessing); err != nil {
			return err
		}
		if err := visitNativeTransactionChanges(tx.TxApplyProcessing, uint32(i), walk); err != nil {
			return err
		}
		if err := walk(NativeChangePosition{Scope: NativePostApplyFeeChanges, TransactionIndex: uint32(i)}, tx.PostTxApplyFeeProcessing); err != nil {
			return err
		}
	}
	for i, upgrade := range upgrades {
		if err := walk(NativeChangePosition{Scope: NativeUpgradeChanges, UpgradeIndex: uint32(i)}, upgrade.Changes); err != nil {
			return err
		}
	}
	return nil
}

func visitNativeTransactionChanges(meta xdr.TransactionMeta, txIndex uint32, walk func(NativeChangePosition, xdr.LedgerEntryChanges) error) error {
	var before, after xdr.LedgerEntryChanges
	var operations []xdr.OperationMeta
	var modernOperations []xdr.OperationMetaV2
	beforeScope := NativeTxChangesBefore
	switch {
	case meta.V == 0 && meta.Operations != nil:
		operations = *meta.Operations
	case meta.V == 1 && meta.V1 != nil:
		beforeScope = NativeV1TxChanges
		before, operations = meta.V1.TxChanges, meta.V1.Operations
	case meta.V == 2 && meta.V2 != nil:
		before, operations, after = meta.V2.TxChangesBefore, meta.V2.Operations, meta.V2.TxChangesAfter
	case meta.V == 3 && meta.V3 != nil:
		before, operations, after = meta.V3.TxChangesBefore, meta.V3.Operations, meta.V3.TxChangesAfter
	case meta.V == 4 && meta.V4 != nil:
		before, modernOperations, after = meta.V4.TxChangesBefore, meta.V4.Operations, meta.V4.TxChangesAfter
	default:
		return fmt.Errorf("unknown or missing transaction metadata arm %d at transaction index %d", meta.V, txIndex)
	}

	if err := walk(NativeChangePosition{Scope: beforeScope, TransactionIndex: txIndex}, before); err != nil {
		return err
	}
	for i, operation := range operations {
		if err := walk(NativeChangePosition{Scope: NativeOperationChanges, TransactionIndex: txIndex, OperationIndex: uint32(i)}, operation.Changes); err != nil {
			return err
		}
	}
	for i, operation := range modernOperations {
		if err := walk(NativeChangePosition{Scope: NativeOperationChanges, TransactionIndex: txIndex, OperationIndex: uint32(i)}, operation.Changes); err != nil {
			return err
		}
	}
	return walk(NativeChangePosition{Scope: NativeTxChangesAfter, TransactionIndex: txIndex}, after)
}

func nativeChangeKey(change xdr.LedgerEntryChange) (xdr.LedgerKey, error) {
	var entry *xdr.LedgerEntry
	switch change.Type {
	case xdr.LedgerEntryChangeTypeLedgerEntryCreated:
		entry = change.Created
	case xdr.LedgerEntryChangeTypeLedgerEntryUpdated:
		entry = change.Updated
	case xdr.LedgerEntryChangeTypeLedgerEntryRemoved:
		if change.Removed != nil {
			return *change.Removed, nil
		}
	case xdr.LedgerEntryChangeTypeLedgerEntryState:
		entry = change.State
	case xdr.LedgerEntryChangeTypeLedgerEntryRestored:
		entry = change.Restored
	default:
		return xdr.LedgerKey{}, fmt.Errorf("unsupported ledger entry change arm %d", change.Type)
	}
	if entry == nil {
		return xdr.LedgerKey{}, fmt.Errorf("missing payload for ledger entry change arm %d", change.Type)
	}
	return entry.LedgerKey()
}
