# HelpHive

HelpHive helps NGOs, volunteers, and CSR partners coordinate responses to local community needs. NGO workers can submit field reports through a web form, survey photo, voice note, or WhatsApp. Administrators can review uncertain reports and dispatch volunteers. CSR partners can track contributions and export impact reports.

## Run locally

From the repository root, use Docker with the Compose plugin to start the app, PostgreSQL, and Redis.

```sh
docker compose up --build
```

Open [HelpHive on localhost](http://localhost:3000) and check [API health](http://localhost:3000/api/health). The backend initializes and seeds the demo database at startup. Wait for `schemaReady` to be `true` before signing in.

The demo accounts use the password `kindred123`.

| Role | Email |
| --- | --- |
| Admin | `admin@helphive.org` |
| NGO worker | `ngo@helphive.org` |
| Volunteer | `volunteer@helphive.org` |
| CSR partner | `csr@helphive.org` |

### Run without Docker

With Node.js 20 and PostgreSQL server tools installed, the development script can start a dedicated local database on port 55432. It finds the binaries through `pg_config`. Set `PG_BIN_DIR` to override that location.

```sh
npm --prefix backend ci
npm --prefix backend run dev
```

The app defaults to port 8080 outside Compose. To use an existing database, copy [the environment template](.env.example) to `.env`, set `DATABASE_URL`, and run `npm --prefix backend start`. The selected database must be writable by the configured PostgreSQL user.

Gemini transcription and extraction require `GEMINI_API_KEY`. WhatsApp replies use the Twilio settings in the environment template. Redis backs the optional dispatch index and can be disabled locally with `DISPATCH_USE_REDIS=false`. The backend uses JSONB for coordinates by default and supports PostGIS through `DB_LOCATION_MODE=postgis`.

## Repository layout

```text
backend/
  server.js       Backend startup and HTTP server lifecycle
  config/         Environment, paths, and dispatch settings
  database/       PostgreSQL connection, Sequelize models, schema setup, and seed loader
  domain/         Task, volunteer, need classification, and matching rules
  http/           Express app, middleware, and feature routes
  services/       Accounts, tasks, intake, reporting, and dispatch workflows
  lib/            Shared date, coordinate, and value helpers
  runtime/        Backend startup state
  data/           Demo seed data
  migrations/     SQL migrations
  templates/      CSR report template
  scripts/        Database migration command
  tests/          Backend tests
frontend/
  public/         Served HTML, CSS, browser JavaScript, and image assets
  design-assets/  Reference imagery outside the published site
  firebase.json   Firebase Hosting configuration
scripts/
  dev-local.js    Local PostgreSQL and app startup
docker-compose.yml
```

## Application flows

| Flow | What to look for |
| --- | --- |
| Intake and review | NGO workers submit needs in `report.html`. `/api/manual-need`, `/api/surveys`, `/api/voice`, and `/api/whatsapp` accept reports. Admins review flagged results through `/api/review-queue`. |
| Volunteer dispatch | `intelligence.html` shows live tasks on a Leaflet map. The backend uses H3 and an optional Redis index for nearby candidates, with live updates over `/dispatch/ws`. |
| CSR reporting | `impact.html` and `csr-dashboard.html` show contributions and impact. The API exposes company stats and publishes generated reports under `/generated-reports/`. |

## Checks and deployment

```sh
npm --prefix backend test
docker compose config --quiet
```

Express and Firebase Hosting serve the same files from `frontend/public/`. The browser uses the same origin for the API on localhost and the configured Cloud Run endpoint on hosted pages. The backend Dockerfile uses the repository root as its build context.
