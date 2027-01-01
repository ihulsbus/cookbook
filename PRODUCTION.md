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
   `authentik Admins` is the simple way), create a token for it under
   *Directory > Tokens and App passwords*, and put that in `.env` as
   `AUTHENTIK_API_TOKEN`. Two settings matter:
   - *Intent* has to be **API Token**. The app password that comes with a new
     service account does not work.
   - Turn **Expiring** off. By default a token stops working after one day.

### How fast household changes arrive

The access token carries someone's households. The blueprint lets it last 5
minutes (**Access Token validity** of the provider `cookbook-web`), so that is
how long someone who was removed can still open the shared recipes. The website
also renews the token when someone returns to it, so new members rarely wait.

Update the website before you shorten this on a running installation: an older
version shows the start page when it is reloaded with an expired token.

### The login page

Without this, people log in on Authentik's own page.

1. Under *Flows and Stages > Flows*, choose **Import** and pick
   `authentik/blueprints/gourmedy-authentication-flow.yaml`. It adds the flow
   `gourmedy-authentication`, which works like the default login but has its own
   title.
2. Under *System > Brands*, edit the brand of `auth.gourmedy.com` and choose
   that flow as **Authentication flow**. The logo, icon and background are set
   there too. For a logo per theme, upload `gourmedy-logo-light.svg` (the black
   one, for light mode) and `gourmedy-logo-dark.svg` (the white one) under
   *Customization > Files*, and enter `gourmedy-logo-%(theme)s.svg` as the logo.
3. To leave out "Log in to continue to Cookbook Web.", add this to the brand's
   **Custom CSS**:
   ```css
   :host(ak-stage-identification) ak-flow-card > form > p:first-child { display: none; }
   ```

4. For "Forgot password?" and recovery links, import
   `authentik/blueprints/gourmedy-recovery-flow.yaml` the same way, and choose
   `gourmedy-recovery` as **Recovery flow** in the brand. Links you make as an
   administrator then work at once. "Forgot password?" shows up too, and that
   needs a mail server: set these for both Authentik containers, the server and
   the worker, and recreate them:
   ```
   AUTHENTIK_EMAIL__HOST=smtp.example.com
   AUTHENTIK_EMAIL__PORT=587
   AUTHENTIK_EMAIL__USERNAME=...
   AUTHENTIK_EMAIL__PASSWORD=...
   AUTHENTIK_EMAIL__USE_TLS=true
   AUTHENTIK_EMAIL__FROM=gourmedy@example.com
   ```
   Then try it: `docker compose exec worker ak test_email you@example.com`,
   with the name your compose file gives the worker.

Stay logged in as an administrator, and try the login in a private window.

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
3. Prepare the databases. The last command makes the one for notifications, with
   `NOTIFICATION_DB_PASSWORD` from `.env`. `owner` becomes the owner of every
   existing recipe and ingredient. It is the UUID of your user in Authentik: the `uuid` field at
   `https://auth.gourmedy.com/api/v3/core/users/?username=<you>`.
   `users_password` is `USERS_DB_PASSWORD` from `.env`.
   ```bash
   docker exec -i <postgres> psql -U <admin> -d postgres \
     -v owner=<uuid> -v users_password=<password> < upgrade-from-v2.sql
   docker exec -i <postgres> psql -U <admin> -d postgres <<'SQL'
   CREATE USER notification WITH PASSWORD '<password>';
   CREATE DATABASE notification OWNER notification;
   SQL
   ```
   The first one stops with an explanation if ingredients have to be merged or a unit is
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
   And tell notification-service who is in which household:
   ```bash
   docker compose run --rm user-service --republish-memberships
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
for path in recipe metadata/tag ingredient instruction/search images/search user/me/households notification bff/recipes; do
  curl -s -o /dev/null -w "%{http_code} $path\n" "https://api.gourmedy.com/api/v2/$path"
done
docker compose logs --tail 20 recipe-service
```

search-service has no endpoints yet, so it always answers 404.

If the profile says "Your households could not be loaded.", user-service cannot
use Authentik. Try its token in the folder of the compose file. Both lines have
to start with 200; `Token invalid/expired` means that the token is wrong, has
expired or is not an API token:

```bash
TOKEN="$(sed -n 's/^AUTHENTIK_API_TOKEN=//p' .env)"
for path in users groups; do
  curl -s -w '\n%{http_code} '"$path"'\n' -H "Authorization: Bearer $TOKEN" \
    "https://auth.gourmedy.com/api/v3/core/$path/?page_size=1" | grep -oE '"detail":"[^"]*"|^[0-9]{3} [a-z]+$'
done
```

After changing `.env`, run `docker compose up -d user-service`.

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

## Adding notifications to a running installation

1. Make the database. Add `NOTIFICATION_DB_PASSWORD` to `.env`, with a new
   password from `openssl rand -hex 24`, and use the same one here:
   ```bash
   docker exec -i <postgres> psql -U <admin> -d postgres <<'SQL'
   CREATE USER notification WITH PASSWORD '<password>';
   CREATE DATABASE notification OWNER notification;
   SQL
   ```
   The backups below are of all databases, so they include this one.
2. Replace the compose file on the server, and start. The image is a new package
   on GitHub, which can start out private: see step 1 above.
   ```bash
   docker compose pull && docker compose up -d
   ```
3. Once notification-service runs, tell it who is in which household. Without
   this, sharing a recipe with an existing household notifies nobody. This
   itself notifies nobody either, and can be repeated:
   ```bash
   docker compose logs --tail 5 notification-service
   docker compose run --rm user-service --republish-memberships
   ```

## Updating

```bash
docker compose pull && docker compose up -d
```

`COOKBOOK_VERSION=master` and `FRONTEND_VERSION=master` follow the master branch
of their repository, so this installs whatever was merged last.

The services update their own databases when they start, so there is nothing to
run by hand. Make a backup first if you want to be able to go back:
an older version may not understand the updated data.

```bash
docker exec <postgres> pg_dumpall -U <admin> > backup.sql
```

Backups of the ingredient database made before the names of ingredients were
compared with `public.unaccent` stop with "function unaccent(unknown, text)
does not exist" when they are restored. The data in them is complete. Correct
the backup first:

```bash
sed "s/SELECT unaccent('unaccent', /SELECT public.unaccent('public.unaccent', /" backup.sql > backup-fixed.sql
```

### Filling in the allergens

Every ingredient starts with 14 unknown allergens. `ingredient-service` can fill
in many at once from [`allergens.csv`](ingredient-service/allergens.csv), which
has a line for each ingredient of the seeded catalog. Unknown is safe and a wrong "free
from" is not, so **check that list yourself first**. The top of the file explains
how it works.

1. Copy the list to the server, next to `docker-compose.yml`.
2. See what it would do. This stores nothing. It names every ingredient that
   would change and every one that would still have unknown allergens:
   ```bash
   docker compose run --rm -T ingredient-service -import-allergens < allergens.csv
   ```
3. Correct the list, add ingredients that are not on it, and repeat step 2
   until you agree with the result.
4. Store it:
   ```bash
   docker compose run --rm -T ingredient-service -import-allergens -apply < allergens.csv
   ```

It only fills in unknown allergens and never changes what is already recorded, so
you can run it again whenever the list has grown. A line that starts with `!`
shows where the list and the website disagree; the website wins. In the change
log these changes are by "System". To correct a mistake, edit the ingredient on
the website.

### From RabbitMQ 3.13 to 4.4

Needed once, for an installation that still runs `rabbitmq:3-management-alpine`.
RabbitMQ only supports going to 4.4 through 4.2, and there is no way back, so
make a backup first.

Install the latest version of the services first. Older ones keep retrying a
message that fails for as long as RabbitMQ 4.4 runs.

1. Stop RabbitMQ, back up its data, and start it again:
   ```bash
   docker compose stop rabbitmq
   sudo cp -a <DATA_DIR>/rabbitmq/data <DATA_DIR>/rabbitmq/data-3.13
   docker compose start rabbitmq
   ```
   Recipes can still be saved in the meantime. Their events wait in the
   database until RabbitMQ is back.
2. Turn on the features that the next version expects:
   ```bash
   docker exec rabbitmq rabbitmqctl enable_feature_flag all
   ```
3. Set the image of `rabbitmq` in the compose file to
   `rabbitmq:4.2-management-alpine`, run `docker compose up -d rabbitmq`, wait
   until `docker compose ps` calls it healthy, and repeat step 2.
4. Do the same with `rabbitmq:4.4-management-alpine`, step 2 included.
5. Check that the queues are still there, and that the services are running:
   ```bash
   docker exec rabbitmq rabbitmqctl list_queues name type messages
   docker compose ps
   ```

## Afterwards

- MinIO's console and RabbitMQ's management page only listen on the server
  itself. Reach them with `ssh -L 9001:localhost:9001 -L 15672:localhost:15672 <server>`.
- Pictures of recipes are private: they are shown through links that expire.
  Only `logo/` and `splash/` in the bucket are public.
