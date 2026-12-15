package extract

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/stellar/go-stellar-sdk/processors/token_transfer"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/toid"
)

// ExtractTokenTransfers extracts unified token transfer events from the
// already-decoded LedgerCloseMeta using the SDK's token_transfer.EventsProcessor.
// Covers transfer, mint, burn, clawback, and fee events from both classic and
// Soroban operations.
func ExtractTokenTransfers(input *LedgerInput) ([]TokenTransferData, error) {
	eventsProcessor := token_transfer.NewEventsProcessorForUnifiedEvents(input.NetworkPassphrase)

	events, err := eventsProcessor.EventsFromLedger(input.LCM)
	if err != nil {
		return nil, fmt.Errorf("failed to extract token transfer events: %w", err)
	}

	if verifyErr := token_transfer.VerifyEvents(input.LCM, input.NetworkPassphrase, true); verifyErr != nil {
		log.Printf("Warning: Token transfer event verification failed for ledger %d: %v", input.Sequence, verifyErr)
	}

	var transfers []TokenTransferData

	// One counter per transaction, over the ledger's events in order. The
	// list has no index of its own and no attribute combination identifies
	// a transfer, so this is the row's identity.
	eventIndexByTx := make(map[string]uint32)

	for _, event := range events {
		var from, to *string
		var amount string

		switch evt := event.Event.(type) {
		case *token_transfer.TokenTransferEvent_Transfer:
			from = strPtr(evt.Transfer.From)
			to = strPtr(evt.Transfer.To)
			amount = evt.Transfer.Amount
		case *token_transfer.TokenTransferEvent_Mint:
			to = strPtr(evt.Mint.To)
			amount = evt.Mint.Amount
		case *token_transfer.TokenTransferEvent_Burn:
			from = strPtr(evt.Burn.From)
			amount = evt.Burn.Amount
		case *token_transfer.TokenTransferEvent_Clawback:
			from = strPtr(evt.Clawback.From)
			amount = evt.Clawback.Amount
		case *token_transfer.TokenTransferEvent_Fee:
			from = strPtr(evt.Fee.From)
			amount = evt.Fee.Amount
		default:
			log.Printf("Warning: Unknown token transfer event type in ledger %d", input.Sequence)
			continue
		}

		amountFloat, _ := strconv.ParseFloat(amount, 64)
		amountFloat = amountFloat * 0.0000001

		eventMeta := event.GetMeta()
		toMuxed, err := muxedDestination(to, eventMeta.ToMuxedInfo)
		if err != nil {
			return nil, fmt.Errorf("ledger %d transaction %s: %w", input.Sequence, eventMeta.TxHash, err)
		}
		eventIndex := eventIndexByTx[eventMeta.TxHash]
		eventIndexByTx[eventMeta.TxHash] = eventIndex + 1
		transactionID := toid.New(int32(input.Sequence), int32(eventMeta.TransactionIndex), 0).ToInt64()

		var operationID *int64
		var operationIndex *int32
		if eventMeta.OperationIndex != nil {
			opIdx := int32(*eventMeta.OperationIndex)
			opID := toid.New(int32(input.Sequence), int32(eventMeta.TransactionIndex), opIdx).ToInt64()
			operationID = &opID
			operationIndex = &opIdx
		}

		asset, assetType, assetCode, assetIssuer := getAssetFromTokenTransferEvent(event)

		transfers = append(transfers, TokenTransferData{
			LedgerSequence:  input.Sequence,
			TransactionHash: eventMeta.TxHash,
			TransactionID:   transactionID,
			OperationID:     operationID,
			OperationIndex:  operationIndex,
			EventIndex:      eventIndex,
			EventType:       event.GetEventType(),
			From:            from,
			To:              to,
			ToMuxed:         toMuxed,
			Asset:           asset,
			AssetType:       assetType,
			AssetCode:       assetCode,
			AssetIssuer:     assetIssuer,
			Amount:          amountFloat,
			AmountRaw:       amount,
			ContractID:      eventMeta.ContractAddress,
			ClosedAt:        input.ClosedAt,
			CreatedAt:       time.Now().UTC(),
			LedgerRange:     input.LedgerRange,
			EraID:           input.EraID,
		})
	}

	return transfers, nil
}

func muxedDestination(to *string, info *token_transfer.MuxedInfo) (*string, error) {
	if to == nil {
		return nil, nil
	}
	if (strings.HasPrefix(*to, "W") && strkey.IsValidMuxedContractAddress(*to)) ||
		(strings.HasPrefix(*to, "M") && strkey.IsValidMuxedAccountEd25519PublicKey(*to)) {
		return to, nil
	}
	if info == nil {
		return nil, nil
	}
	id, ok := info.Content.(*token_transfer.MuxedInfo_Id)
	if !ok {
		return nil, nil
	}

	switch {
	case strkey.IsValidContractAddress(*to):
		var muxed strkey.MuxedContract
		if err := muxed.SetContractID(*to); err != nil {
			return nil, err
		}
		muxed.SetID(id.Id)
		address, err := muxed.Address()
		if err != nil {
			return nil, err
		}
		return &address, nil
	case strkey.IsValidEd25519PublicKey(*to):
		var muxed strkey.MuxedAccount
		if err := muxed.SetAccountID(*to); err != nil {
			return nil, err
		}
		if muxed.Ed25519() == [32]byte{} {
			// The null account has no multiplexed form.
			return nil, nil
		}
		muxed.SetID(id.Id)
		address, err := muxed.Address()
		if err != nil {
			return nil, err
		}
		return &address, nil
	default:
		return nil, nil
	}
}

func getAssetFromTokenTransferEvent(event *token_transfer.TokenTransferEvent) (assetConcat, assetType string, assetCode, assetIssuer *string) {
	if event.GetAsset().GetNative() {
		return "native", "native", nil, nil
	}

	issued := event.GetAsset().GetIssuedAsset()
	if issued != nil {
		if len(issued.AssetCode) > 4 {
			assetType = "credit_alphanum12"
		} else {
			assetType = "credit_alphanum4"
		}
		assetCode = &issued.AssetCode
		assetIssuer = &issued.Issuer
		assetConcat = fmt.Sprintf("%s:%s:%s", assetType, issued.AssetCode, issued.Issuer)
		return
	}

	return "unknown", "unknown", nil, nil
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
