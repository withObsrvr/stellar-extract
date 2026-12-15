package extract

import (
	"os"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/processors/token_transfer"
	"github.com/stellar/go-stellar-sdk/strkey"
)

func readPubnetLedger(t *testing.T, path string) *LedgerInput {
	t.Helper()
	compressed, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := zstd.NewReader(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()
	raw, err := decoder.DecodeAll(compressed, nil)
	if err != nil {
		t.Fatal(err)
	}
	input, err := NewLedgerInputFromXDR(raw, network.PublicNetworkPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	return input
}

func TestPubnetAccountSignerRemovals(t *testing.T) {
	input := readPubnetLedger(t, "testdata/pubnet-49265371.xdr.zst")
	const account = "GA3PBHVCNV6NRHE5VFX6I4MAGI4W4X77TSWX2EFBBHFNEJAW2WI7LGFB"
	removed := map[string]bool{
		"GAFUOL6SLCHL3QKCCO3HWRHIAN5FYRBU6L7HXLC3TVDH2YKYJ2452L3C": false,
		"GBWNQXPKWIZCN2LJM2AGXGHBUVR6TUS25ZXWTZITQOGTM6EWL6FN56TC": false,
	}
	rows, err := ExtractAccountSigners(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if _, expected := removed[row.Signer]; row.AccountID != account || !expected {
			continue
		}
		if row.LedgerSequence != 49265371 || !row.Deleted || row.Weight != 0 {
			t.Errorf("wrong removal row: %+v", row)
		}
		removed[row.Signer] = true
	}
	for signer, found := range removed {
		if !found {
			t.Errorf("missing deletion row for %s", signer)
		}
	}
}

func TestPubnetLedgerCloseTimePrecision(t *testing.T) {
	for _, fixture := range []struct {
		path string
		ms   int64
	}{
		{"testdata/pubnet-49265371.xdr.zst", 1701437745000},
		{"testdata/pubnet-65997147.xdr.zst", 1797277031065},
	} {
		input := readPubnetLedger(t, fixture.path)
		rows, err := ExtractLedgers(input)
		if err != nil {
			t.Fatal(err)
		}
		row := rows[0]
		if row.ClosedAtMs.UnixMilli() != fixture.ms || !row.ClosedAt.Equal(time.UnixMilli(fixture.ms).Truncate(time.Second)) {
			t.Errorf("ledger %d closed at %s and %s, want millisecond timestamp %d", input.Sequence, row.ClosedAt, row.ClosedAtMs, fixture.ms)
		}
		if row.NodeID == nil || row.Signature == nil {
			t.Errorf("ledger %d has no SCP signature", input.Sequence)
		}
	}
}

func TestMuxedContractDestinationEncoding(t *testing.T) {
	contract, err := strkey.Encode(strkey.VersionByteContract, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	const id = uint64(1<<63 + 42)
	encoded, err := muxedDestination(&contract, token_transfer.NewMuxedInfoFromId(id))
	if err != nil || encoded == nil {
		t.Fatalf("muxedDestination: address %v, error %v", encoded, err)
	}
	muxed, err := strkey.DecodeMuxedContract(*encoded)
	if err != nil {
		t.Fatal(err)
	}
	base, err := muxed.ContractID()
	if err != nil || base != contract || muxed.ID() != id {
		t.Fatalf("decoded contract %q and id %d, error %v", base, muxed.ID(), err)
	}
}
