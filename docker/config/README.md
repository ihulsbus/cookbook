# docker-compose config files

Each microservice's `config.yaml` is mandatory - `viper.ReadInConfig()`
(see `<service>/internal/config/initFuncs.go`) fatals at startup if it
can't find one, regardless of what environment variables are set. So
`docker-compose.yml` mounts a real file into each service's container at
`/config/config.yaml` instead of trying to configure it via
`environment:`.

The files mounted are the `config.yaml.example` files, which work as they
are with the Postgres, RabbitMQ, MinIO and Authentik in that same compose
file. They only hold passwords for those local containers. Containers are
addressed by their docker-compose service names (`postgres`, `rabbitmq`),
except where browsers need the same address: `s3.localhost` is MinIO and
`auth.localhost` is Authentik.

## Changing a setting

To use your own settings, for example those of another Authentik, copy
every example and tell docker-compose to use the copies:

```bash
for d in docker/config/*/; do
  cp "${d}config.yaml.example" "${d}config.yaml"
done
echo "CONFIG_FILE=config.yaml" >> .env
docker-compose up -d
```

Both `config.yaml` and `.env` are gitignored, so your copies never get
committed. After changing one, run `docker-compose restart <service>` -
each service's `viper.WatchConfig()` also picks up most changes live, but a
restart is the reliable way to be sure.

## Keeping `.example` in sync

If you add a new config key a service reads (a new `shared/httpclient`
dependency's base URL, say), update that service's `config.yaml.example`
too, with the docker-compose-network-appropriate value (container
hostnames like `postgres`/`rabbitmq`/`recipe-service`, not `localhost` -
unlike `cmd/<service>/config.yaml`, these run the service itself inside
a container on `cookbook-network`, not on your host).
