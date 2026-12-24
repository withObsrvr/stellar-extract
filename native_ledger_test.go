package extract

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"
)

func TestNativeLedgerReference(t *testing.T) {
	for _, seq := range []uint32{49265371, 65997147} {
		t.Run(fmt.Sprint(seq), func(t *testing.T) {
			fixture := readPubnetLedger(t, fmt.Sprintf("testdata/pubnet-%d.xdr.zst", seq))
			lcm := fixture.LCM
			raw, err := lcm.MarshalBinary()
			if err != nil {
				t.Fatal(err)
			}
			source := NativeSource{NetworkPassphrase: fixture.NetworkPassphrase, NetworkID: network.ID(fixture.NetworkPassphrase),
				ChainEpoch: "pubnet", Sequence: seq, LedgerHash: lcm.LedgerHeaderHistoryEntry().Hash,
				Digest: sha256.Sum256(raw), Reference: "committed-fixture"}
			batch, err := ExtractNativeLedger(context.Background(), source, raw)
			if err != nil {
				t.Fatal(err)
			}
			wantOps, wantEvents := 0, 0
			for _, envelope := range lcm.TransactionEnvelopes() {
				wantOps += len(envelope.Operations())
			}
			for i := 0; i < lcm.CountTransactions(); i++ {
				meta := lcm.TxApplyProcessing(i)
				if m, ok := meta.GetV3(); ok && m.SorobanMeta != nil {
					wantEvents += len(m.SorobanMeta.Events) + len(m.SorobanMeta.DiagnosticEvents)
				}
				if m, ok := meta.GetV4(); ok {
					wantEvents += len(m.Events) + len(m.DiagnosticEvents)
					for _, op := range m.Operations {
						wantEvents += len(op.Events)
					}
				}
			}
			evicted, err := lcm.EvictedLedgerKeys()
			if err != nil {
				t.Fatal(err)
			}
			declaredUpgrades := len(lcm.LedgerHeaderHistoryEntry().Header.ScpValue.Upgrades)
			if len(batch.Transactions) != lcm.CountTransactions() || len(batch.Operations) != wantOps ||
				len(batch.Events) != wantEvents || len(batch.Evictions) != len(evicted) ||
				len(batch.Upgrades) != declaredUpgrades+len(lcm.UpgradesProcessing()) {
				t.Fatalf("native occurrence counts differ from XDR at ledger %d", seq)
			}
			for i, tx := range batch.Transactions {
				if tx.Index != uint32(i) || tx.Result.TransactionHash != lcm.TransactionHash(i) {
					t.Fatalf("wrong transaction coordinate at index %d", i)
				}
			}
			for _, op := range batch.Operations {
				results, _ := lcm.TransactionResultPair(int(op.TransactionIndex)).OperationResults()
				want := int(op.Index) < len(results)
				if (op.Result != nil) != want {
					t.Fatalf("wrong result presence for %d/%d", op.TransactionIndex, op.Index)
				}
			}
			if seq == 65997147 && batch.Header.Header.ScpValue.Ext.V != xdr.StellarValueTypeStellarValueSignedMs {
				t.Fatal("protocol 30 close-time discriminant lost")
			}
			source.Digest[0] ^= 1
			if _, err := ExtractNativeLedger(context.Background(), source, raw); err == nil {
				t.Fatal("accepted a mismatched source digest")
			}
		})
	}
}
