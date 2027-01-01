# Docker Compose Setup for Cookbook Microservices

This docker-compose configuration provides all the infrastructure dependencies needed to run the Cookbook microservices locally.

## Services Included

### Database (PostgreSQL 18)
- **Single PostgreSQL instance** on Port 5432
- **8 separate databases** (one per microservice):
  - `recipe` (user: recipe)
  - `ingredient` (user: ingredient)
  - `instruction` (user: instruction)
  - `metadata` (user: metadata)
  - `image` (user: image)
  - `search` (user: search)
  - `users` (user: users)
  - `notification` (user: notification)

### Storage
- **MinIO** (S3-compatible), from Chainguard's images because MinIO no longer
  publishes its own:
  - API: Port 9000
  - Console: Port 9001 (http://localhost:9001)
  - Bucket: `cbhbe`
  - Credentials: `admin` / `adminpassword`

### Message Queue
- **RabbitMQ 4.4**:
  - AMQP: Port 5672
  - Management UI: Port 15672 (http://localhost:15672)
  - Credentials: `admin` / `wENbwHUirBwZQbHpRB46egb9C`

### Monitoring
- **Prometheus** (optional): Port 9090 (http://localhost:9090/alerts), only
  reachable from this machine
  - Start it with `docker compose --profile monitoring up -d`
  - Scrapes every service and RabbitMQ's queues, and evaluates the alert rules
    in `monitoring/alerts.yml`

### Authentication
- **Authentik**: Port 9100 (http://auth.localhost:9100), only reachable from
  this machine
  - Users to log in to the app with: `demo` (also an admin of the app) and
    `friend`, both with password `cookbook`
  - Authentik's own admin: `akadmin` / `adminpassword`
  - Set up by the blueprints in `authentik/blueprints` (the same ones a real
    instance uses) and `authentik/local` (the users, only for this compose file)

### Reverse Proxy
- **Traefik 3**:
  - HTTP: Port 80
  - Dashboard: Port 8080 (http://localhost:8080)
  - Auto-discovers services with Docker labels
  - Checks each service's `/health/live` and stops routing to one that fails

## Quick Start

### 1. Ensure init script is executable
```bash
chmod +x init-db.sh
```

### 2. Service configuration

There is nothing to prepare: the services use the `config.yaml.example` files
in `docker/config`. See `docker/config/README.md` to change a setting.

### 3. Start everything
```bash
docker-compose up -d
```

This will start:
- PostgreSQL with automatic database initialization
- MinIO with automatic bucket creation
- RabbitMQ
- Traefik reverse proxy
- Authentik with two users
- The microservices, once Authentik is ready. That takes about a minute the
  first time.

### 4. Verify all services are running
```bash
docker-compose ps
```

All services should show status as "Up" or "Up (healthy)". Only the
infrastructure reports "healthy": the microservices' images contain no tools
to run a check with, so Traefik checks those. Their state is on the Traefik
dashboard. `minio-init` creates the bucket and exits.

### 5. Verify databases were created
```bash
docker exec -it cookbook-postgres psql -U admin -d postgres -c '\l'
```

You should see all 8 databases listed: `recipe`, `ingredient`, `instruction`, `metadata`, `image`, `search`, `users` and `notification`.

### 6. Check service health
```bash
# Check all logs
docker-compose logs -f

# Check specific service
docker-compose logs -f postgres
docker-compose logs -f rabbitmq
```

### 7. Access Management Interfaces

- **MinIO Console**: http://localhost:9001
  - Username: `admin`
  - Password: `adminpassword`
  - View and manage S3 buckets and objects

- **RabbitMQ Management**: http://localhost:15672
  - Username: `admin`
  - Password: `wENbwHUirBwZQbHpRB46egb9C`
  - Monitor queues, exchanges, and messages

- **Authentik**: http://auth.localhost:9100/if/admin/
  - Username: `akadmin`
  - Password: `adminpassword`
  - Manage users, groups and the login of the app

- **Traefik Dashboard**: http://localhost:8080
  - View routing rules and service health

## Connecting Your Microservices

`docker-compose up` starts the Go microservices themselves too (not just
infrastructure) - each reads its configuration from a file mounted into
its container, not from environment variables. See
`docker/config/README.md` for how to change a setting.

## Frontend

To run `cookbook-frontend` against this compose stack's backend instead
of the real production API:

```bash
cd ../cookbook-frontend   # sibling directory to this repo
npm install               # first time only
npm run start:local
```

This uses the `local` Angular configuration (`angular.json`), which
swaps in `src/environments/environment.local.ts` - pointed at
`http://localhost` (this compose file's Traefik entrypoint, which routes
`/api/v2/*` to each backend service by path) instead of
`https://api.gourmedy.com`, and at the local Authentik. Open
http://localhost:4200 and log in as `demo` or `friend`.

The backend services' CORS config (`docker/config/*/config.yaml.example`) already
allows `http://localhost:4200`, the default `ng serve` origin - no
further setup needed on that side.

## Database Connections

All databases are in the **same PostgreSQL instance** on port **5432**:

| Service | Host | Port | Database | Username | Password |
|---------|------|------|----------|----------|----------|
| Recipe | localhost | 5432 | recipe | recipe | recipe_pass |
| Ingredient | localhost | 5432 | ingredient | ingredient | ingredient_pass |
| Instruction | localhost | 5432 | instruction | instruction | instruction_pass |
| Metadata | localhost | 5432 | metadata | metadata | metadata_pass |
| Image | localhost | 5432 | image | image | image_pass |
| Search | localhost | 5432 | search | search | search_pass |
| User | localhost | 5432 | users | users | users_pass |
| Notification | localhost | 5432 | notification | notification | notification_pass |

### Connect with psql
```bash
# Recipe database
psql -h localhost -p 5432 -U recipe -d recipe

# Ingredient database
psql -h localhost -p 5432 -U ingredient -d ingredient

# List all databases as admin
psql -h localhost -p 5432 -U admin -d postgres -c '\l'

# Connect as admin and switch databases
psql -h localhost -p 5432 -U admin -d postgres
\c recipe
\c ingredient
```

### Direct docker exec
```bash
# Access PostgreSQL container directly
docker exec -it cookbook-postgres psql -U admin -d postgres

# Inside psql, switch databases:
\c recipe
\c ingredient
\c instruction
\l  # list all databases
```

## Managing the Stack

### Stop all services
```bash
docker-compose stop
```

### Start all services
```bash
docker-compose start
```

### Restart all services
```bash
docker-compose restart
```

### Restart a specific service
```bash
docker-compose restart postgres
docker-compose restart rabbitmq
```

### Stop and remove all containers
```bash
docker-compose down
```

### Stop and remove all containers + volumes (⚠️ deletes all data)
```bash
docker-compose down -v
```

### View logs
```bash
# All services
docker-compose logs -f

# Specific service
docker-compose logs -f postgres
docker-compose logs -f rabbitmq
docker-compose logs -f minio

# Last 100 lines
docker-compose logs --tail=100 postgres
```

### Check resource usage
```bash
docker stats
```

## Authentik Configuration

Authentik provides OAuth2/OIDC authentication. See
`authentik/blueprints/cookbook-oidc.yaml` for the public `cookbook-web`
application/provider setup (frontend login), and
`authentik/blueprints/cookbook-service.yaml` for the confidential provider
backend services use for service-to-service calls.

### Environment Variables for Services

```bash
export cbb_auth0_domain=https://your-authentik-host/application/o/cookbook-web/
export cbb_auth0_clientid=cookbook-web
export cbb_auth0_audience=cookbook-web
```

## Troubleshooting

### Databases not created

Check if the init script ran:
```bash
docker-compose logs postgres | grep "All databases"
```

If not found, the script may not have executed. Recreate:
```bash
docker-compose down -v
chmod +x init-db.sh
docker-compose up -d
```

### Check which databases exist
```bash
docker exec -it cookbook-postgres psql -U admin -d postgres -c '\l'
```

### Manually create missing database
`init-db.sh` only runs on an empty volume. After an update that adds a service,
such as notification-service, create its database yourself and then run
`docker-compose up -d`:
```bash
docker exec -it cookbook-postgres psql -U admin -d postgres
```
Then run:
```sql
CREATE USER notification WITH PASSWORD 'notification_pass';
CREATE DATABASE notification OWNER notification;
```

### MinIO bucket not created

Check minio-init logs:
```bash
docker-compose logs minio-init
```

Restart bucket creation:
```bash
docker-compose restart minio-init
```

Verify bucket exists:
```bash
docker-compose run --rm minio-init ls myminio
```

### Database connection refused

Check if PostgreSQL is healthy:
```bash
docker-compose ps postgres
docker-compose logs postgres
```

Wait for health check to pass:
```bash
# PostgreSQL may take 30-60 seconds to be fully ready
docker-compose logs -f postgres | grep "database system is ready"
```

### RabbitMQ not starting

Clear the volume and restart:
```bash
docker-compose down
docker volume rm cookbook_rabbitmq-data
docker-compose up -d rabbitmq
```

### Services exit with "oidc: discovery failed"

They cannot reach Authentik, or it has not applied its blueprints:
```bash
docker-compose ps authentik
docker-compose logs authentik-worker | grep -i blueprint
```

### Port conflicts

If ports are already in use:

```bash
# Check what's using the port
sudo lsof -i :5432  # PostgreSQL
sudo lsof -i :9000  # MinIO
sudo lsof -i :5672  # RabbitMQ

# Stop conflicting service or change port in docker-compose.yml
```

### Services can't connect to each other

Ensure you're using the correct network. From inside containers, use service names:
- Database: `postgres:5432`
- RabbitMQ: `rabbitmq:5672`
- MinIO: `minio:9000`, or `s3.localhost:9000` for image-service (see `docker-compose.yml`)

From your host machine (running services locally), use `localhost`.

### Clear all data and start fresh

```bash
# Stop everything and remove volumes
docker-compose down -v

# Remove any orphaned volumes
docker volume prune

# Start fresh
docker-compose up -d
```

## Network

All services are connected via the `cookbook-network` bridge network. Services can communicate with each other using their service names:
- `postgres` - PostgreSQL database
- `rabbitmq` - Message queue
- `minio` - S3-compatible storage
- `traefik` - Reverse proxy
- `authentik` - Login, as `auth.localhost:9100`

## Data Persistence

Data is persisted in Docker volumes:
- `postgres-data` - All 8 databases
- `minio-data` - S3 bucket data and objects
- `rabbitmq-data` - Message queue data and configurations
- `authentik-postgres-data` - Authentik's users and settings

### Backup database

```bash
# Backup all databases
docker exec cookbook-postgres pg_dumpall -U admin > backup_$(date +%Y%m%d).sql

# Backup specific database
docker exec cookbook-postgres pg_dump -U recipe recipe > recipes_backup_$(date +%Y%m%d).sql

# Backup with compression
docker exec cookbook-postgres pg_dump -U recipe recipe | gzip > recipes_backup_$(date +%Y%m%d).sql.gz
```

### Restore database

```bash
# Restore all databases
docker exec -i cookbook-postgres psql -U admin < backup.sql

# Restore specific database
docker exec -i cookbook-postgres psql -U recipe recipe < recipes_backup.sql

# Restore from compressed backup
gunzip -c recipes_backup.sql.gz | docker exec -i cookbook-postgres psql -U recipe recipe
```

### Backup MinIO data

```bash
# List all buckets
docker-compose run --rm minio-init ls myminio

# Mirror bucket to local directory
mkdir -p minio-backup
docker-compose run --rm --user 0 -v "$PWD/minio-backup:/backup" minio-init mirror myminio/cbhbe /backup

# Or use docker cp
docker cp minio:/data ./minio-backup
```

## Performance Tips

### Increase PostgreSQL shared buffers
Edit docker-compose.yml:
```yaml
postgres:
  command: postgres -c shared_buffers=256MB -c max_connections=200
```

### Increase RabbitMQ memory limit
Put this in a file named `memory.conf`:
```ini
vm_memory_high_watermark.absolute = 1GB
```
and edit docker-compose.yml:
```yaml
rabbitmq:
  volumes:
    - ./memory.conf:/etc/rabbitmq/conf.d/90-memory.conf:ro
```

### Enable MinIO caching
Edit docker-compose.yml:
```yaml
minio:
  environment:
    MINIO_CACHE: "on"
    MINIO_CACHE_DRIVES: "/cache"
  volumes:
    - minio-cache:/cache
```

## Benefits of Single PostgreSQL Instance

✅ **Simpler management** - One container instead of 6
✅ **Lower resource usage** - Shared PostgreSQL processes
✅ **Easier backups** - Single pg_dumpall command
✅ **Faster startup** - One healthcheck instead of 6
✅ **Better performance** - Shared buffer pool and connection pooling
✅ **Logical isolation** - Each service still has its own database and user
✅ **Transaction support** - Can use distributed transactions if needed

While each microservice has its own database, they share the same PostgreSQL instance, which is ideal for local development and testing.

## Production Considerations

For production deployments:

1. **Separate PostgreSQL instances** - Consider one database per service for true isolation
2. **Managed services** - Use AWS RDS, Azure Database, or GCP Cloud SQL
3. **Secrets management** - Use Vault, AWS Secrets Manager, or Kubernetes secrets
4. **High availability** - Set up PostgreSQL replication and failover
5. **Monitoring** - Add Prometheus, Grafana, and alerting
6. **Backups** - Automated daily backups with retention policies
7. **SSL/TLS** - Enable SSL for all database connections
8. **Resource limits** - Set CPU and memory limits for all containers
9. **Security** - Change all default passwords and use strong credentials
10. **Network isolation** - Use separate networks for different service tiers
