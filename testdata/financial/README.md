# Financial table fixtures

These 14 inputs cover financial filings, earnings releases, and small HTML examples for line breaks, inline XBRL and single-row tables. Run `go test -count=1 -run '^TestFinancialTableFixtures$' .` from the module root to check all 79 published tables through `htmldoc.Tables`.

Each fixture has a gzip-compressed HTML input. Its entry in [the manifest](cases.json) records whether to keep single-row tables, the number of published tables and the expected CSV for each table. CSV filenames end in the one-based position of the table in the HTML. The manifest also records its position among the tables returned by the extractor.

## Reviewed CSVs

The suite uses the original reference CSV for 68 tables. For the other 11, the manifest’s `filingCSV` field points to an expectation checked against the HTML. The original and reviewed CSVs are both included. [Reviewed CSVs](reviewed/)

| Filing and source tables | What the reviewed CSV preserves |
|---|---|
| Alpha Metallurgical Resources, 15 | Dollar signs on both periods’ accrued capital expenditures. |
| Hims & Hers, 3 and Celsius, 5 | The unaudited caption and the assets heading occupy separate rows. |
| Celsius, 29, 41, 43 | Both parentheses around negative amounts. |
| Celsius, 15, 17, 39, 40, 59 | Period amounts, signs and units in the columns where they appear in the filing. |

To inspect those 11 differences, run `go test -count=1 -run '^TestFinancialTableFixtures$' . -args -require-reference-csv`. This diagnostic compares all 79 outputs with their original references and returns a failing status when any CSV differs.
