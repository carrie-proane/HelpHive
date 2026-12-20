# HelpHive

HelpHive helps NGOs, volunteers and CSR partners coordinate responses to local community needs, from field reports and volunteer dispatch to impact reporting.

## Tech stack

| Layer | Technology |
| --- | --- |
| Backend | Go, standard HTTP library, WebSockets |
| Database | PostgreSQL, PostGIS support |
| Dispatch | Redis, H3, optional OSRM or GraphHopper routing |
| Frontend | HTML, CSS and browser JavaScript |
| Media and reporting | Tesseract OCR, Gemini, Twilio, Chromium |
| Deployment | Docker Compose, Make |

## Run locally

### Prebuilt release

Download `HelpHive-v1.0.0-linux-amd64.tar.gz` from the [GitHub Releases page](https://github.com/carrie-proane/HelpHive/releases/tag/v1.0.0). The archive contains the prebuilt Go backend image and Docker Compose configuration for x86-64 Docker hosts.

With Docker Compose, Make and OpenSSL installed, extract the archive and start HelpHive.

```sh
tar -xzf HelpHive-v1.0.0-linux-amd64.tar.gz
cd HelpHive-v1.0.0-linux-amd64
make start
```

The first startup loads the backend image and downloads PostgreSQL and Redis. It also initializes the database and creates the local signing key.

### Run from source

From the repository root, run:

```sh
make start
```

The Makefile prepares `.env` if needed, builds the Go backend and starts the services in the background. See the [environment template](.env.example) for optional configuration.

| Command | Purpose |
| --- | --- |
| `make setup` | Prepare the local environment |
| `make start` | Build or load the image and start HelpHive |
| `make stop` | Stop all services and retain database data |
| `make restart` | Restart the running containers |
| `make logs` | Follow application logs |
| `make test` | Run the Go test suite from source |

### Access the application

| URL | Purpose |
| --- | --- |
| [http://localhost:3000](http://localhost:3000) | HelpHive |
| [http://localhost:3000/api/health](http://localhost:3000/api/health) | HTTP server health |
| [http://localhost:3000/api/ready](http://localhost:3000/api/ready) | Database readiness |

Wait for readiness to report `schemaReady: true` before signing in. The Go server serves the frontend and API from the same origin.

### Demo accounts

All demo accounts use the password `kindred123`.

| Role | Email |
| --- | --- |
| Administrator | `admin@helphive.org` |
| NGO worker | `ngo@helphive.org` |
| Volunteer | `volunteer@helphive.org` |
| Second volunteer | `buddy@helphive.org` |
| CSR partner | `csr@helphive.org` |

Startup seeds demo accounts on a fresh database. Set `SEED_DEMO_DATA=false` in `.env` before starting with a new volume to skip the fixtures.

## Features

### Accounts and access

- Role-based authentication for administrators, NGO workers, volunteers and CSR partners.
- User profiles, trust scores, leaderboard and volunteer rewards.
- NGO registration and organization-level task statistics.

### Report intake and verification

- Manual needs and GPS-backed reports.
- Survey OCR, voice transcription and WhatsApp intake (external integrations require configuration).
- Confidence-based review queues and administrator corrections.
- Coordinator vetting for high-impact reports.
- Nearby report corroboration, verification decisions and protected media evidence.

### Volunteer dispatch

- Location-based task discovery and skill-aware volunteer matching.
- Redis geospatial indexing and H3 spatial cells.
- Optional road routing through OSRM or GraphHopper, with straight-line fallback estimates.
- Automatic task offers through WebSockets and a durable PostgreSQL queue.
- Accept, decline, rematch and complete task workflows, with feedback and trust updates.
- Buddy-team matching for high-risk tasks and volunteer SOS alerts.

### Dashboards and CSR reporting

- Live issue maps, overview metrics and locality-based alerts.
- Administrator dashboard for review queues, vetting, SOS and open tasks.
- CSR contribution tracking, impact indicators and funded task receipts.
- Date and NGO filters, with protected PDF report export.

## Repository layout

```text
backend/
  cmd/helphive/   Go entry point and server lifecycle
  internal/      API, PostgreSQL stores and domain logic
  data/          Demo seed data
  migrations/    SQL migrations
  Dockerfile     Go backend container
frontend/
  public/        HTML, CSS, JavaScript and assets
  firebase.json  Firebase Hosting configuration
scripts/         Release packaging
.github/         Release automation
Makefile        Local development commands
docker-compose.yml
```

The Go backend implements all 44 original API routes and their 10 compatibility aliases, with additional readiness, protected downloads and WebSocket support. The original Express backend is preserved on the [original/node-backend](https://github.com/carrie-proane/HelpHive/tree/original/node-backend) branch.
