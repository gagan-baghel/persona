# Map tiles fixtures

The base map under an extension's `map` component (`schema/wire/map-tiles.schema.json`, #20774,
`docs/extensions/extensions.md` "Base map").

`descriptors.json` pins what `manager.json`'s `map_tiles` makes of `GET /api/v1/map-tiles`:

| Rule | Cases |
| --- | --- |
| No `map_tiles` section is AMap's tiles: GCJ-02, zoom 3 to 18, the attribution in the caller's language. | `no_map_tiles_section_is_amaps_tiles`, `amaps_attribution_is_in_the_callers_language` |
| An own `url` is WGS-84 from zoom 0 to 18 unless it says otherwise, and shows its own attribution. | `an_own_source_is_wgs84_from_zoom_0_to_18_unless_it_says`, `an_own_source_with_its_zooms_and_coordinates` |
| `url: ""` switches the base map off: the answer is `{}`. | `an_empty_url_switches_the_base_map_off` |
| A source the manager cannot use is no base map, said once when it starts (`refused`): not https, without `{z}`, `{x}` or `{y}`, unknown coordinates, zooms out of order. | `an_http_url_is_no_base_map`, `a_url_without_y_is_no_base_map`, `unknown_coordinates_are_no_base_map`, `zooms_out_of_order_are_no_base_map` |

- Structure: `{"version": 1, "cases": [...]}`; `input.config` is the `map_tiles` section, `input.lang` the caller's
  language; `expected.source` is the address template the manager fetches from, `expected.map_tiles` the answer.
  The `v=` at the end of `tiles` is the first 12 hex digits of SHA-256 over the template, coordinates and zooms.

`gcj02.json` pins the shift an app applies to the component's WGS-84 points before drawing them on GCJ-02 tiles: the
same as the AMap extension's conversion (inside mainland China, Hong Kong, Macau and Taiwan, coarse boxes with their
neighbours cut out), compared to 1e-8 degrees.

- All places are public city centres; none is anyone's own.
- Run: `cd server && go test ./internal/extmgr -run MapTiles`, `cd web && npx vitest run src/lib/map-tiles.test.ts`;
  `python3 scripts/test/test_wire_schema.py` checks every answer names exactly the schema's fields.
