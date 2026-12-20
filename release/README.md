# HelpHive prebuilt release

This bundle contains the Go backend Docker image, the Compose configuration and the local launcher. The included image uses the `linux/amd64` container architecture and can run on Linux x86-64, Windows with Docker Desktop in Linux-container mode, and Intel macOS with Docker Desktop. Apple Silicon can use amd64 emulation. Linux x86-64 is the tested environment.

Install and start Docker with Docker Compose. On Linux or Windows using WSL 2 with Docker integration, install Make and OpenSSL, then open a terminal in the extracted directory and run:

```sh
make start
```

Windows PowerShell and macOS users can follow the [platform-specific release instructions](https://github.com/carrie-proane/HelpHive/releases). With a signing key set in `.env`, load the included image and start the application using Docker Compose:

```sh
docker image load -i helphive-image.tar.gz
docker compose up -d
```

On Apple Silicon, set `DOCKER_DEFAULT_PLATFORM=linux/amd64` when starting Compose.

Open http://localhost:3000 when http://localhost:3000/api/ready reports `schemaReady: true`.

The first startup loads the included backend image, downloads PostgreSQL and Redis, and initializes demo data. All demo accounts use `kindred123`.

| Role | Email |
| --- | --- |
| Administrator | admin@helphive.org |
| NGO worker | ngo@helphive.org |
| Volunteer | volunteer@helphive.org |
| Second volunteer | buddy@helphive.org |
| CSR partner | csr@helphive.org |

Use `make logs`, `make restart` and `make stop` or the equivalent `docker compose logs -f`, `docker compose restart` and `docker compose down` commands. PostgreSQL data persists between restarts.
