### Use with Honeycomb.io

#### Example

```sh
export HONEYCOMB_API_KEY=MYAPIKEY
./terraformer import honeycombio --resources=board,trigger
```

For `board`, install `honeycombio/honeycombio` **>= 0.44.0, < 1.0.0** so
refresh includes preset filters. Terraformer imports flexible boards by board
ID. It skips classic boards, unknown panel types, incomplete panel identities
and boards with queries outside the selected datasets. The provider removed
`honeycombio_board` in 0.43.0. Regenerate old plans; do not rename classic
state to `honeycombio_flexible_board` or manage a board under both types.

Use `--filter=board=BOARD_ID` to select a board. Select `query`,
`query_annotation` and `slo` separately if you also want their resources.
Flexible board panels reference saved queries by ID, not by dataset name.
To connect a dataset-scoped query to its dataset, import `board,query,dataset`
together with connections enabled.

#### List of supported Honeycomb resources

* `board`
  * `honeycombio_flexible_board`
* `burn_alert`
  * `honeycombio_burn_alert`
* `column`
  * `honeycombio_column`
* `dataset`
  * `honeycombio_dataset`
* `query`
  * `honeycombio_query`
* `query_annotation`
  * `honeycombio_query_annotation`
* `derived_column`
  * `honeycombio_derived_column`
* `trigger`
  * `honeycombio_trigger`
* `slo`
  * `honeycombio_slo`

Select `trigger,query` to include trigger queries and `slo,burn_alert,derived_column`
to include burn alerts and derived columns. `--datasets` scopes discovery; it
does not select the `dataset` resource.

#### A note about Environment-wide assets

If no datasets are specified via the `--datasets` argument, and the API key is *not* for a Honeycomb Classic environment, the `__all__` dataset for Environment-wide assets (e.g. derived columns, boards) will be appended to the dataset list.

If you wish to import a specific list of datasets *including* environment-wide assets (e.g. derived columns, boards) you must add `__all__` to the list of provided datasets.

```sh
export HONEYCOMB_API_KEY=MYAPIKEY
./terraformer import honeycombio --resources=derived_column,board --datasets=__all__,my.service
```
