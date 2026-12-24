package extract

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
)

func TestVisitNativeLedgerEntryChanges(t *testing.T) {
	for _, ledger := range []uint32{49265371, 65997147} {
		t.Run(fmt.Sprint(ledger), func(t *testing.T) {
			input := readPubnetLedger(t, fmt.Sprintf("testdata/pubnet-%d.xdr.zst", ledger))
			lcm := input.LCM
			expected := map[NativeChangePosition]xdr.LedgerEntryChange{}
			add := func(position NativeChangePosition, source xdr.LedgerEntryChanges) {
				for ordinal, change := range source {
					position.ChangeIndex = uint32(ordinal)
					if _, exists := expected[position]; exists {
						t.Fatalf("duplicate reference position %+v", position)
					}
					expected[position] = change
				}
			}
			for i := 0; i < lcm.CountTransactions(); i++ {
				tx := uint32(i)
				add(NativeChangePosition{Scope: NativeFeeChanges, TransactionIndex: tx}, lcm.FeeProcessing(i))
				meta := lcm.TxApplyProcessing(i)
				switch meta.V {
				case 2:
					add(NativeChangePosition{Scope: NativeTxChangesBefore, TransactionIndex: tx}, meta.V2.TxChangesBefore)
					for j, op := range meta.V2.Operations {
						add(NativeChangePosition{Scope: NativeOperationChanges, TransactionIndex: tx, OperationIndex: uint32(j)}, op.Changes)
					}
					add(NativeChangePosition{Scope: NativeTxChangesAfter, TransactionIndex: tx}, meta.V2.TxChangesAfter)
				case 3:
					add(NativeChangePosition{Scope: NativeTxChangesBefore, TransactionIndex: tx}, meta.V3.TxChangesBefore)
					for j, op := range meta.V3.Operations {
						add(NativeChangePosition{Scope: NativeOperationChanges, TransactionIndex: tx, OperationIndex: uint32(j)}, op.Changes)
					}
					add(NativeChangePosition{Scope: NativeTxChangesAfter, TransactionIndex: tx}, meta.V3.TxChangesAfter)
				case 4:
					add(NativeChangePosition{Scope: NativeTxChangesBefore, TransactionIndex: tx}, meta.V4.TxChangesBefore)
					for j, op := range meta.V4.Operations {
						add(NativeChangePosition{Scope: NativeOperationChanges, TransactionIndex: tx, OperationIndex: uint32(j)}, op.Changes)
					}
					add(NativeChangePosition{Scope: NativeTxChangesAfter, TransactionIndex: tx}, meta.V4.TxChangesAfter)
				default:
					t.Fatalf("unexpected fixture transaction metadata version %d", meta.V)
				}
				if lcm.V == 2 {
					add(NativeChangePosition{Scope: NativePostApplyFeeChanges, TransactionIndex: tx}, lcm.V2.TxProcessing[i].PostTxApplyFeeProcessing)
				}
			}
			for i, upgrade := range lcm.UpgradesProcessing() {
				add(NativeChangePosition{Scope: NativeUpgradeChanges, UpgradeIndex: uint32(i)}, upgrade.Changes)
			}
			if len(expected) == 0 {
				t.Fatal("fixture has no change occurrences")
			}
			err := VisitNativeLedgerEntryChanges(lcm, func(row NativeLedgerEntryChange) error {
				want, ok := expected[row.Position]
				if !ok {
					t.Fatalf("unexpected change position %+v", row.Position)
				}
				if !reflect.DeepEqual(row.Change, want) {
					t.Fatalf("change payload differs at %+v", row.Position)
				}
				if want.Removed != nil && !reflect.DeepEqual(row.Key, *want.Removed) {
					t.Fatalf("removal key differs at %+v", row.Position)
				}
				delete(expected, row.Position)
				return nil
			})
			if err != nil || len(expected) != 0 {
				t.Fatalf("visit error %v; missing %d source changes", err, len(expected))
			}
		})
	}
}

func TestVisitNativeLedgerEntryChangesReturnsFailures(t *testing.T) {
	input := readPubnetLedger(t, "testdata/pubnet-65997147.xdr.zst")
	sinkErr := errors.New("injected sink failure")
	calls := 0
	err := VisitNativeLedgerEntryChanges(input.LCM, func(NativeLedgerEntryChange) error {
		calls++
		return sinkErr
	})
	if !errors.Is(err, sinkErr) || calls != 1 {
		t.Fatalf("visited %d changes with error %v, want one call and the sink failure", calls, err)
	}

	err = VisitNativeLedgerEntryChanges(xdr.LedgerCloseMeta{V: 255}, func(NativeLedgerEntryChange) error {
		t.Fatal("visited a change in unsupported close metadata")
		return nil
	})
	if err == nil {
		t.Fatal("unsupported close metadata was accepted")
	}
}
