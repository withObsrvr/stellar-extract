# Pubnet ledger fixtures

Both files contain one bare LedgerCloseMeta XDR from
`gs://obsrvr-stellar-ledger-data-pubnet-data/landing/ledgers/pubnet`,
compressed with zstd level 19.

| Ledger range | Coverage | Uncompressed SHA-256 |
| --- | --- | --- |
| 49,265,371 | Two SetOptions signer removals on a surviving account | `01cebcc78673b3296ef5663be2d9a05400832a0b8198d41dd009641c830fe7b1` |
| 65,997,147 | Protocol 30 signed close value with a 65 ms fractional part | `a24aebc3f1f28c30702bc88515723601c353b87f401e326f8b2150c84a2fe218` |

The signer expectations come from stellar-etl's accounts/trustlines golden
output for ledgers 49,265,302 through 49,265,400 (commit b5c870c).
