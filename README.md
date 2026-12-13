# HelpHive

HelpHive helps NGOs, volunteers, and CSR partners coordinate responses to local community needs. NGO workers can submit field reports, administrators can review reports and dispatch volunteers, and CSR partners can track contributions and export impact reports.

## Run locally

From the repository root, use Docker Compose to build the Go backend and start it alongside PostgreSQL and Redis.

```sh
docker compose up --build
```

Open [HelpHive on localhost](http://localhost:3000). The Go server serves the public pages. [Health](http://localhost:3000/api/health) checks the HTTP process and [readiness](http://localhost:3000/api/ready) checks PostgreSQL connectivity.

To test sign-in, use an existing HelpHive database with user records and set `JWT_SECRET` to a key of at least 32 bytes before starting the backend. Compose reads the key from the shell or the root `.env` file. The Go preview serves public pages while the database or signing key is unconfigured.

### Run without Docker

Install Go 1.26 or newer. From the backend directory, run:

```sh
HOST=127.0.0.1 PORT=8081 go run ./cmd/helphive
```

Open [the Go preview](http://127.0.0.1:8081). For sign-in, export `DATABASE_URL` and `JWT_SECRET` in the same shell. See the [environment template](.env.example) for example settings.

## Migration status

The Go backend serves public files, health and readiness probes, sign-in, and current-user lookup. Schema setup, demo seeding, signup, profile updates, intake, task dispatch, dashboard data, and reporting are still being migrated. A fresh PostgreSQL volume can pass the connectivity check while the HelpHive schema is still pending.

The `orginal/node-backend` branch preserves the Express implementation as a reference for porting and comparing workflows. The Go branch retains the database migrations, demo seed data, OCR language data, CSR report template, and browser JavaScript.

## Repository layout

```text
backend/
  cmd/helphive/   Go entry point and server lifecycle
  internal/      HTTP routes, PostgreSQL access, configuration, and feature rules
  data/          Demo seed data
  migrations/    SQL migrations
  templates/     CSR report template
  Dockerfile     Go backend container
frontend/
  public/        Served HTML, CSS, browser JavaScript, and image assets
  firebase.json  Firebase Hosting configuration
docker-compose.yml
```

## Checks

Run `go test ./...` and `go vet ./...` from the backend directory. Run `docker compose config --quiet` from the repository root to validate the Compose configuration.
