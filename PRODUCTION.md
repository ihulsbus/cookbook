# Production on a single server

`docker-compose.prod.yml` runs the backend and the website behind an existing Traefik. It is
one file: the services' configuration is part of it, and passwords come from an
`.env` file next to it.

## What has to be there

- Docker Compose 2.23.1 or newer.
- A Docker network `main` with
  - **Traefik**, with an entrypoint `websecure-public` that serves
    `gourmedy.com`, `api.gourmedy.com` and `s3.gourmedy.com` over HTTPS;
  - **Postgres 18** or newer. Older versions lack `uuidv7()`, which the
    services use. Moving to a new major version takes a dump and a restore.
- **Authentik** at `https://auth.gourmedy.com`, set up as below.

## Authentik

1. Copy `authentik/blueprints/cookbook-oidc.yaml` into a folder that is mounted
   under `/blueprints` in both Authentik containers. It is applied within a few
   minutes, or at once from *Customization > Blueprints*.
2. Check the result. This has to answer with JSON, not with a 404; the services
   do not start without it:
   ```bash
   curl https://auth.gourmedy.com/application/o/cookbook-web/.well-known/openid-configuration
   ```
3. Add yourself to the groups `cookbook-user` and `cookbook-admin`, and everyone
   else to `cookbook-user`.
4. Create a service account for user-service, which looks up users and manages
   households. Give it access to users and groups (membership of
   `authentik Admins` is the simple way), create an **API token** for it, and put
   that in `.env` as `AUTHENTIK_API_TOKEN`.

## Upgrading from the feature-V2-microservices images

Do this in the folder of the current `docker-compose.yml`. The name of that
folder is part of the name of MinIO's volume, so in another folder your
pictures would seem to be gone.

1. Copy `docker-compose.prod.yml`, `prod.env.example` and
   `docker/prod/upgrade-from-v2.sql` to the server, and fill in the settings:
   ```bash
   cp prod.env.example .env && chmod 600 .env
   ```
   Use new passwords for MinIO and RabbitMQ. The old ones are in this
   repository, and MinIO is reachable from the internet.
2. Stop the old version and back up the databases:
   ```bash
   docker compose down
   docker exec <postgres> pg_dumpall -U <admin> > backup-before-upgrade.sql
   ```
3. Prepare the databases. `owner` becomes the owner of every existing recipe
   and ingredient. It is the UUID of your user in Authentik: the `uuid` field at
   `https://auth.gourmedy.com/api/v3/core/users/?username=<you>`.
   `users_password` is `USERS_DB_PASSWORD` from `.env`.
   ```bash
   docker exec -i <postgres> psql -U <admin> -d postgres \
     -v owner=<uuid> -v users_password=<password> < upgrade-from-v2.sql
   ```
   It stops with an explanation if ingredients have to be merged or a unit is
   unknown. Fix that and run it again.
4. Replace the compose file and start:
   ```bash
   mv docker-compose.yml docker-compose.v2.yml
   mv docker-compose.prod.yml docker-compose.yml
   docker compose up -d
   ```
5. Tell the other services who owns the existing recipes. Without this, their
   ingredients, instructions and pictures stay hidden:
   ```bash
   docker compose run --rm recipe-service --republish-access
   ```

Existing recipes are private to their owner afterwards; before, everyone could
see them. The old `config.yaml` files and the `*-service` folders under
`/datalake/docker/cookbook` are no longer used.

To go back: restore the backup, and start `docker-compose.v2.yml`. That also
needs the old passwords of RabbitMQ and MinIO.

## Checking

Without a login, every service answers 401. A 404 means that Traefik does not
see it or that it is down, 502 or 503 that it is starting:

```bash
for path in recipe metadata/tag ingredient instruction/search images/search user/me/households bff/recipes; do
  curl -s -o /dev/null -w "%{http_code} $path\n" "https://api.gourmedy.com/api/v2/$path"
done
docker compose logs --tail 20 recipe-service
```

search-service has no endpoints yet, so it always answers 404.

The website itself has to answer 200:

```bash
curl -s -o /dev/null -w "%{http_code}\n" https://gourmedy.com/app/home
```

## Adding the website to a running installation

1. The image comes from the `cookbook-frontend` repository, which publishes it
   after a merge to master. A new package on GitHub can start out private. If
   the server may not download it, make the package public in its settings on
   GitHub, or run `docker login ghcr.io` on the server.
2. Replace the compose file on the server. `FRONTEND_VERSION` in `.env` is
   optional, and `master` by default.
3. Start it. The website needs a backend that is at least as new, so update
   both:
   ```bash
   docker compose pull && docker compose up -d
   ```

## Updating

```bash
docker compose pull && docker compose up -d
```

`COOKBOOK_VERSION=master` and `FRONTEND_VERSION=master` follow the master branch
of their repository, so this installs whatever was merged last.

## Afterwards

- MinIO's console and RabbitMQ's management page only listen on the server
  itself. Reach them with `ssh -L 9001:localhost:9001 -L 15672:localhost:15672 <server>`.
- Pictures of recipes are private: they are shown through links that expire.
  Only `logo/` and `splash/` in the bucket are public.
