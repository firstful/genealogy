# genealogy

Sutliff family genealogy website (genealogy.ffilt.us).

- **Stack:** Go HTTP server + static SPA frontend + SQLite (pure Go, `modernc.org/sqlite`).
- **Data:** YAML is the source of record under `data/` (`people/*.yaml` per surname branch, `relationships.yaml`, `events/*.yaml`, `meta.yaml`). CI validates it and compiles it into the server image as `genealogy.sqlite`.
- **Provenance:** every person and event carries `sources` citations; events carry `status` (primary/alternate/disputed/retracted) and `confidence`. Research diary and daily-job output are reviewed via git history.
- **API:** `GET /healthz`, `GET /api/tree`, `GET /api/person/{id}`.
- **Cron:** k8s CronJob rebuilds the SQLite DB from the seed on schedule (and on demand).

## Local build

```bash
go build -o genealogy ./cmd/server
./genealogy build --seed data --db data/genealogy.sqlite   # validates, then compiles
DB_PATH=data/genealogy.sqlite WEB_DIR=web ./genealogy
```

The build exits nonzero and lists every problem if the YAML has unknown IDs, missing citations, or bad status/confidence values.

## Updating the tree

Edit the YAML under `data/` (or let the daily research job add cited facts), commit, push. CI builds a new image; bump the image tag in `reeds/sutliff-cluster` (`apps/genealogy/deployment.yaml`). The CronJob also rebuilds the DB from the baked seed on its schedule.

## Data notes

Seed data is compiled from publicly available records indexes and family-provided information. Living persons are shown with minimal genealogical detail. Treat as a starting map, not an authoritative legal record.
