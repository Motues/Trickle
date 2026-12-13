# Third-party notices

## Umami

The dashboard layout and visual language (top navigation, typographic metric
strip, stacked bar chart, hairline ranking tables) are adapted from
[Umami](https://github.com/umami-software/umami), the open-source analytics
project. Trickle reimplements them in Vue 3 with hand-written CSS and SVG; it
does not bundle Umami's React components or runtime.

Umami is distributed under the MIT License:

```text
MIT License

Copyright (c) 2022 Umami Software, Inc. <hello@umami.is>

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

## Umami tracker

`tracker/` vendors the Umami tracker script (v3.5.1) and is covered by the same
MIT license above.

## GeoIP database

`internal/collect/data/dbip-country-lite.mmdb.gz` is a copy of the DB-IP Lite
country database, embedded in the binary at build time.

The optional city database that the settings page downloads
(`dbip-city-lite-YYYY-MM.mmdb.gz`, stored under `TRICKLE_GEOIP_DIR`) is the same
DB-IP Lite City product. It is not distributed with Trickle; each instance
downloads it directly from DB-IP.

> IP Geolocation by DB-IP (<https://db-ip.com>)

DB-IP Lite is licensed under the Creative Commons Attribution 4.0 International
License (CC BY 4.0): <https://creativecommons.org/licenses/by/4.0/>. The copy is
refreshed with `scripts/fetch-geoip.mjs`; see `docs/en/configuration.md`.

## World map geometry

`web/src/assets/world-map.ts` is generated from Natural Earth
`ne_110m_admin_0_countries` (with `ne_50m_admin_0_countries` for Singapore, Hong
Kong, and Macao) by `scripts/build-world-map.mjs`, projected with the Miller
cylindrical projection and simplified for the dashboard. The South China Sea
nine-dash line comes from Natural Earth's
`ne_10m_admin_0_boundary_lines_maritime_indicator_chn` layer, and the Paracel /
Spratly groups and Scarborough Reef markers are derived from
`ne_10m_admin_0_countries`. Natural Earth data is in the public domain:
<https://www.naturalearthdata.com/about/terms-of-use/>.
