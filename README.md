# genealogy

Sutliff family genealogy website (genealogy.ffilt.us).

- **Stack:** Go HTTP server + static SPA frontend + SQLite (pure Go, `modernc.org/sqlite`).
- **Data:** `data/seed.json` is the source of record. The server/cron builds `genealogy.sqlite` from it.
- **API:** `GET /healthz`, `GET /api/tree`, `GET /api/person/{id}`.
- **Cron:** k8s CronJob rebuilds the SQLite DB from the seed on schedule (and on demand).

## Local build

```bash
go build -o genealogy ./cmd/server
./genealogy build --seed data/seed.json --db data/genealogy.sqlite
DB_PATH=data/genealogy.sqlite WEB_DIR=web ./genealogy
```

## Updating the tree

Edit `data/seed.json`, commit, push. CI builds a new image; bump the image tag in `reeds/sutliff-cluster` (`apps/genealogy/deployment.yaml`). The CronJob also rebuilds the DB from the baked seed on its schedule.

## Data notes

Seed data is compiled from publicly available records indexes and family-provided information. Living persons are shown with minimal genealogical detail. Treat as a starting map, not an authoritative legal record.
