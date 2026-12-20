# Surface map template

Written by the `code-researcher` as `<Run dir>/surface.md` (`agents/code-researcher.md`), for advisory runs only (`specs/ADVISORY.md §5, §14`). `loops surface check` reads it with a strict reader and refuses it on any breach. Keep the headings, the table headers (lower case, that order) and the separator rows.

- `Guarantee` is one sentence with no endpoint, parameter or payload of the report. `Root cause` is one sentence naming the mistake in the code, not the reported path.
- Passes are `P1`, `P2`, … with no gap. Use all five angles (`guarantee`, `root-cause`, `data`, `entry-points`, `history`), no two passes in a row with the same angle, and end with a pass that adds `none`. The last pass is never an `attack` pass.
- Rows are `S1`, `S2`, … with no gap and no leading zero. Every row is added by exactly one pass.
- `state` is `fix` (plan stage), `fixed` (with a test that exists), `safe` (with evidence), `residual` (with the text of what remains) or `open` (review runs only). A `fix` or `fixed` row's evidence is `path::Name`, a relative path with no `..` and a one-word test name.
- Exactly one `Exemptions: none - <how they were searched>` line when no row has kind `exemption`; no such line otherwise (the reader refuses it next to an exemption row).
- One line `No rows of kind <kind>: <how they were searched>` for every other kind without a row (`entry`, `operation`, `input`, `config`, `role`, `adapter`, `extension`, `output`, `pattern`), and none for a kind that has one. Name the list you read in the code: a kind is absent because the code has no such place, not because the report names none.

Copy the block below and replace the placeholders. The rows shown are examples only.

````markdown
# Surface map

Guarantee: <one sentence; no endpoint, parameter or payload of the report>
Root cause: <one sentence: the mistake in the code, wherever it occurs>

## Passes
| pass | angle | searched | added |
|---|---|---|---|
| P1 | guarantee | every reader of orders: grep OrderStore, httpapi routes | S1 |
| P2 | root-cause | customer id taken from the request: grep r.URL.Query, r.Header | S2 |
| P3 | data | every place that returns or logs an order | none |
| P4 | entry-points | all routes in httpapi.go, cmd/shop flags | none |
| P5 | history | git log -S customer, earlier fixes and their tests | none |

## Surface
| id | kind | where | form | state | evidence |
|---|---|---|---|---|---|
| S1 | entry | internal/httpapi/orders.go:40 | GET by id | fix | internal/httpapi/orders_test.go::TestOrderOwnerOnly |
| S2 | exemption | internal/httpapi/auth.go:12 | internal header | residual | a caller who can set the header still reads any order |

No rows of kind operation: <how they were searched>
No rows of kind input: <how they were searched>
No rows of kind config: <how they were searched>
No rows of kind role: <how they were searched>
No rows of kind adapter: <how they were searched>
No rows of kind extension: <how they were searched>
No rows of kind output: <how they were searched>
No rows of kind pattern: <how they were searched>
````
