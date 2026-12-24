package extract

import (
	"errors"
	"strings"
	"testing"
)

func TestExtractAllReportsReaderFailures(t *testing.T) {
	input := readPubnetLedger(t, "testdata/pubnet-49265371.xdr.zst")
	changeErr := errors.New("injected change reader failure")
	txErr := errors.New("injected transaction reader failure")
	input.changesOnce.Do(func() { input.changesErr = changeErr })
	input.transactionsOnce.Do(func() { input.transactionsErr = txErr })

	_, errs := ExtractAll(input)
	for _, group := range []struct {
		cause  error
		tables []string
	}{
		{changeErr, []string{"accounts", "account_signers", "claimable_balances",
			"config_settings", "contract_code", "contract_data", "liquidity_pools",
			"native_balances", "offers", "restored_keys", "trustlines"}},
		{txErr, []string{"contract_creations", "contract_events", "ttl"}},
	} {
		for _, table := range group.tables {
			found := false
			for _, err := range errs {
				if strings.HasPrefix(err.Error(), table+": ") && errors.Is(err, group.cause) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%s did not report %v; got %v", table, group.cause, errs)
			}
		}
	}
}
