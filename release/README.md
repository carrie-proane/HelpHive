# HelpHive prebuilt release

This bundle contains the Go backend Docker image, the Compose configuration and the local launcher. It targets x86-64 (linux/amd64) Docker hosts.

Prerequisites are Docker Compose, Make and OpenSSL.

From the extracted directory, run:

```sh
make start
```

Open http://localhost:3000 when http://localhost:3000/api/ready reports `schemaReady: true`.

The first startup loads the included backend image, downloads PostgreSQL and Redis, and initializes demo data. All demo accounts use `kindred123`.

| Role | Email |
| --- | --- |
| Administrator | admin@helphive.org |
| NGO worker | ngo@helphive.org |
| Volunteer | volunteer@helphive.org |
| Second volunteer | buddy@helphive.org |
| CSR partner | csr@helphive.org |

Use `make logs` to follow the application, `make restart` to restart containers and `make stop` to stop the application while preserving the database.
