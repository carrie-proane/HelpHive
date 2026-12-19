# HelpHive

HelpHive helps NGOs, volunteers, and CSR partners coordinate responses to local community needs. NGO workers can submit field reports, administrators can review reports and dispatch volunteers, and CSR partners can track contributions and export impact reports.

## Tech stack

- **Backend** – Go and its standard HTTP library, with WebSocket notifications.
- **Database** – PostgreSQL with PostGIS support.
- **Dispatch** – Redis geospatial indexing, H3, and optional OSRM or GraphHopper routing.
- **Frontend** – HTML, CSS and browser JavaScript served by Go.
- **Media and reporting** – Tesseract OCR, optional Gemini and Twilio integrations, and Chromium PDF generation.
- **Local deployment** – Docker Compose.

## Run locally

### 1. Configure the environment

Install Docker with Docker Compose. From the repository root, create a local environment file and generate a signing key.

```sh
cp -n .env.example .env
openssl rand -hex 32
```

Open `.env` and paste the generated key into `JWT_SECRET`. Keep demo data enabled for local testing.

```dotenv
JWT_SECRET=your_generated_key
SEED_DEMO_DATA=true
```

### 2. Start the application

From the repository root, run:

```sh
docker compose up --build
```

| URL | Purpose |
| --- | --- |
| [http://localhost:3000](http://localhost:3000) | HelpHive frontend and API |
| [http://localhost:3000/api/health](http://localhost:3000/api/health) | HTTP server health |
| [http://localhost:3000/api/ready](http://localhost:3000/api/ready) | Database and schema readiness |

Wait until readiness reports `schemaReady: true` before signing in. Compose starts Go alongside PostgreSQL and Redis and includes the OCR and PDF-rendering dependencies.

The Go server serves the frontend and API from the same origin, so the same build works on localhost and on a deployed host. A separate static hosting deployment needs a reverse proxy for the API and WebSocket paths.

### 3. Sign in with a demo account

All demo accounts use the password `kindred123`.

| Role | Email |
| --- | --- |
| Administrator | `admin@helphive.org` |
| NGO worker | `ngo@helphive.org` |
| Volunteer | `volunteer@helphive.org` |
| Second volunteer | `buddy@helphive.org` |
| CSR partner | `csr@helphive.org` |

Startup creates the schema on a fresh database. Seeding skips databases that already contain users. Set `SEED_DEMO_DATA=false` before starting with a new volume to skip the demo fixtures.

### 4. Test the application manually

1. Sign in as an NGO worker and submit a manual need or upload a survey image for OCR.
2. Sign in as an administrator and review flagged reports, vet high-impact needs, or run team matching.
3. Sign in as a volunteer, allow browser location access, find nearby tasks, accept a task, complete it and submit feedback. The demo data is centered on Pune.
4. Enable Auto-Assign Mode for an available volunteer. With a nearby task opened by an NGO, verify the automatic WebSocket offer. Accept or decline it, and test rematching with another opted-in volunteer.
5. Raise an SOS as a volunteer, then resolve it as an NGO worker or administrator.
6. Sign in as a CSR partner, inspect impact metrics, filter the results and export a PDF.
7. Test voice transcription and WhatsApp intake with configured providers or the [local provider simulator](#local-provider-simulation).

### 5. Stop the application

Press `Ctrl+C` in the running terminal, then run:

```sh
docker compose down
```

The PostgreSQL volume persists between restarts. Start the application again with `docker compose up --build`.

### Local provider simulation

For local testing of voice transcription, WhatsApp intake and remote road estimates without paid provider credentials, set the following values in `.env` before starting Compose.

```dotenv
TWILIO_ALLOW_UNSIGNED=true
TWILIO_AUTH_TOKEN=
GEMINI_API_KEY=local-test
GEMINI_API_BASE_URL=http://127.0.0.1:58095
DISPATCH_REMOTE_ROUTING=true
ROUTING_ENGINE=osrm
ROUTING_ENGINE_URL=http://127.0.0.1:58095
```

With the application running, use a second terminal and Go 1.26 or newer to build the test-only simulator from the repository root and start it inside the backend container.

```sh
cd backend
CGO_ENABLED=0 GOOS=linux go build -o /tmp/helphive-test-provider ./internal/httpapi/testdata/provider
cd ..
docker compose cp /tmp/helphive-test-provider backend:/tmp/helphive-test-provider
docker compose exec -d backend /tmp/helphive-test-provider
```

The simulator returns deterministic road estimates and media extraction results. Use the Field Desk to upload a voice recording and the [WhatsApp webhook](#whatsapp-webhook-setup) to simulate a conversation. These environment settings are for local testing. Live integrations require actual provider credentials or service URLs.

### Run without Docker

Install Go 1.26 or newer and a C compiler for the H3 spatial-index library. From the backend directory, run:

```sh
HOST=127.0.0.1 PORT=8081 go run ./cmd/helphive
```

Open [the Go preview](http://127.0.0.1:8081). Export `DATABASE_URL` to initialize a PostgreSQL database, `JWT_SECRET` with a key of at least 32 bytes to enable sign-in, and `SEED_DEMO_DATA=true` if you want demo accounts. CSR PDF export requires Chromium or Google Chrome on your PATH, or the executable path in `HELPHIVE_CHROME_BIN`. Docker includes Chromium and its fonts. See the [environment template](.env.example) for example settings.

Survey OCR requires Tesseract with English, Hindi and Marathi language data (included in Docker). For local Tesseract installations you can point `TESSDATA_PREFIX` at the existing trained-data directory. Set `GEMINI_API_KEY` to enable Gemini image extraction and voice transcription. The model names and OCR thresholds can be configured in the environment template. Survey OCR also works with Tesseract alone.

## Features

The Go backend serves public files, health and readiness probes, and account workflows. It initializes the database and can load demo fixtures. Visitors can sign up as volunteers, NGO workers, or corporate partners. Signed-in users can edit their profiles and view the leaderboard. Administrators can look up user trust scores.

NGO workers and administrators can submit manual reports and vet high-impact tasks. Administrators can approve, correct, or reject existing items in the review queue, including the seeded demo review. Approved tasks appear in the live task list. Volunteers can join a task and complete it with feedback, which updates the reporter's trust and awards points.

Signed-in users can submit GPS-backed reports and confirm them through the task API. Nearby reports of the same category can corroborate an existing task. NGO workers and administrators can make a verification decision, which updates each reporter's trust score. The API also accepts manually pinned tasks.

Volunteers can update their location, find nearby open tasks, and accept or leave assignments. Redis indexes eligible tasks and volunteers from a fresh PostgreSQL snapshot during dispatch searches, with direct database searches available when Redis is unavailable. Nearby results and automatic offers can use OSRM or GraphHopper for road distances and travel times, with straight-line estimates as the routing fallback. Accepting or declining a task records the outcome in PostgreSQL. Volunteers can opt in to automatic offers from the task page. New and reopened tasks enter a durable PostgreSQL dispatch queue. Location updates also look for a matching open task when the volunteer is available. The WebSocket delivers pending offers, and volunteers choose whether to accept them.

Administrators can run priority-based volunteer matching, with complete buddy teams required for high-risk tasks, and inspect the H3 spatial grid of available volunteers and unassigned tasks. Volunteers and coordinators can record dispatch outcomes through the API. Task transitions, volunteer availability and trust updates are committed together.

Signed-in users can view the overview metrics, live issue map, and alerts. Alerts group recent reports by need type and locality and weight them by severity and age. The administrator dashboard also shows review and vetting counts, active SOS records, and recent open tasks.

Volunteers can raise SOS alerts, and NGO workers and administrators can view and resolve them. Repeated submissions update an existing active alert without awarding points again. Corporate partners and administrators can register NGO accounts, and signed-in users can view NGO task statistics. Corporate partners see statistics for tasks sponsored by their own company.

Corporate partners and administrators can view company contributions, funded task receipts, impact indicators and monthly activity, filtered by date range and NGO. Go builds the PDF report from the same data using an HTML template and Chromium. Reports are stored in PostgreSQL and require authorized access to download. NGO filtering applies to funded tasks, since contribution records are company-wide.

NGO workers and administrators can submit up to ten survey images per batch or one voice recording (20 MB per file). Go combines Tesseract and optional Gemini image extraction, and uses Gemini for audio transcription. Low-confidence and partially unreadable batches enter the review queue. High-impact clear reports enter coordinator vetting. Tasks, review records and uploaded evidence are saved together in PostgreSQL. Evidence downloads require the reporter's or an administrator's session.

WhatsApp intake accepts locality names or location pins, collects the need type and severity, and creates a task for the NGO desk. High-impact reports enter coordinator vetting. Conversation state, message history and task creation share a database transaction, and repeat deliveries of the same message ID reuse the original reply.

The Go backend implements all 44 original API routes and their 10 compatibility aliases, plus readiness, protected downloads and WebSocket notifications. The original Node.js backend is preserved in the separate backup branch.

### Dispatch integration setup

Redis is enabled by default and uses `REDIS_URL`. Set `DISPATCH_USE_REDIS=false` to use PostgreSQL directly. The indexes are refreshed atomically on each dispatch search, and PostgreSQL still checks assignment eligibility before reserving a task.

To enable remote routing, set `DISPATCH_REMOTE_ROUTING=true`, `ROUTING_ENGINE=osrm` (or `graphhopper`), and `ROUTING_ENGINE_URL` to your routing server's base URL. GraphHopper can also use `ROUTING_ENGINE_API_KEY`. The default request timeout is 800 ms (`DISPATCH_ROUTE_TIMEOUT_MS`), and the five highest-ranked candidates are refined concurrently (`DISPATCH_MAX_ROUTE_CANDIDATES`).

The dispatch worker starts after database setup and consumes queued tasks using the configured dispatch radius. It reserves at most one offer for an available, opted-in volunteer. Declines reopen the task and queue another search, excluding volunteers who already responded. Reports awaiting review or vetting enter the queue when approved and opened.

The browser connects to `/dispatch/ws` using its session token in a WebSocket subprotocol. The server checks the session and origin before upgrading, and replays any pending offer from PostgreSQL. Clients that cannot upgrade can continue using the existing authenticated notification stream at `/api/volunteers/{id}/notifications`. The socket also accepts authenticated location, task intake, accept, decline and dispatch outcome commands.

### WhatsApp webhook setup

Set `TWILIO_AUTH_TOKEN` to your Twilio auth token and `TWILIO_WEBHOOK_URL` to the exact public webhook URL ending in `/api/whatsapp`. Set `TWILIO_ACCOUNT_SID` to check the sending Twilio account. Configure Twilio's incoming WhatsApp webhook to use POST. The server verifies the request signature and returns a TwiML message reply.

For local development without a Twilio account, start with `TWILIO_ALLOW_UNSIGNED=true` and leave `TWILIO_AUTH_TOKEN` empty. Send JSON or form fields such as `From`, `Body`, `MessageSid`, `Latitude` and `Longitude` to `/api/whatsapp`. Local simulation returns a JSON reply. Use a new message ID for each conversational step and the same ID when retrying a message.

For example, simulate a complete report conversation from a test phone number.

```sh
run_id=$(date +%s)
for message in restart Kothrud food stable; do
  curl -fsS http://localhost:3000/api/whatsapp \
    --data-urlencode 'From=whatsapp:+15550001111' \
    --data-urlencode "Body=$message" \
    --data-urlencode "MessageSid=SM${run_id}${message}"
  echo
done
```

The final reply includes the created task ID. Check the task list in the application to see the report.

The baseline in `backend/migrations/` contains the schema produced by the earlier Node setup. Go applies the baseline and subsequent migrations in order and records the applied filenames in `schema_migrations`.

The `original/node-backend` branch on GitHub preserves the Express implementation as a reference. The local backup branch may be named `orginal/node-backend`. The Go backend retains the database migrations, demo seed data and OCR language data, and the frontend uses browser JavaScript.

## Repository layout

```text
backend/
  cmd/helphive/   Go entry point and server lifecycle
  internal/      HTTP routes, PostgreSQL access, configuration, and feature rules
  data/          Demo seed data
  migrations/    SQL migrations
  Dockerfile     Go backend container
frontend/
  public/        Served HTML, CSS, browser JavaScript, and image assets
  firebase.json  Firebase Hosting configuration
docker-compose.yml
```

## Checks

Run `go test ./...` and `go vet ./...` from the backend directory. Run `docker compose config --quiet` and `node --check frontend/public/main.js` from the repository root. Node is only needed for the optional JavaScript syntax check.

The Go test suite includes a route contract test covering all 54 original URL patterns. To exercise the live API, start a separate, freshly seeded Docker Compose instance and run from `backend/`.

```sh
HELPHIVE_E2E_URL=http://127.0.0.1:3000 go test -v ./internal/httpapi -run '^TestMigrationE2E$' -count=1
```

The live suite creates test accounts, tasks, assignments and reports. Use an isolated database. It exercises authentication, role permissions, moderation, task completion, SOS alerts, automatic dispatch, WebSocket delivery, OCR, protected evidence and CSR PDF export.

For the optional voice and WhatsApp checks, follow the [local provider simulation](#local-provider-simulation) setup on the isolated stack, then run from `backend/`.

```sh
HELPHIVE_E2E_URL=http://127.0.0.1:3000 HELPHIVE_E2E_PROVIDERS=true go test -v ./internal/httpapi -run '^TestMigrationE2E$' -count=1
```

The simulator supplies deterministic road estimates and media extraction results. The suite uses real PostgreSQL, Redis, Tesseract and Chromium. Production Gemini, Twilio and third-party routing services require their own configured credentials or endpoints.
