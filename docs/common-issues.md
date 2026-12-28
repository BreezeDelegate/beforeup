# Common Docker Compose problems

## "Port is already allocated"

Another container or program holds the port. `beforeup` names the container and its project. For a program, use `ss -ltnp` on Linux or `netstat -ano` on Windows. If the container belongs to a service you removed from the file, `docker compose up -d --remove-orphans` removes it.

See [Stack Overflow](https://stackoverflow.com/questions/24993704/docker-error-cannot-start-container-port-has-already-been-allocated).

## "I changed .env, but the container still has the old value"

`docker compose restart` restarts the same container with its old settings. `docker compose up -d` recreates it. `beforeup` lists the variables that would change, by name.

Two files are easy to confuse: `.env` and `--env-file` fill the `${VARIABLES}` of the Compose file, while `env_file:` gives variables to the container. Changing `POSTGRES_PASSWORD` or a similar variable does not change the password of a database that already exists.

See [Stack Overflow](https://stackoverflow.com/questions/79036842/docker-not-updating-environment-variables-from-env-file-on-restart).

## "My data disappeared after up"

Usually one of these:

- The volume was renamed, so the container uses a new, empty one. The old one is still there: `docker volume ls`.
- The folder of the project was renamed, or `-p` changed. Compose sees another project and creates new volumes. Use the old name with `-p`, or set `name:` in the file.
- The files were never in a volume. They lived inside the container, and `up` replaced it. These are lost.

`beforeup` warns about all three before it happens.

## "I pulled a new image, but the container runs the old one"

Pulling does not touch containers. `docker compose up -d` recreates those whose image changed. `beforeup` shows them, but does not ask the registry whether a newer image exists: run `docker compose pull` first.

## "Compose recreates a container although I changed nothing"

Look at the reasons in `beforeup`. Frequent ones are an image rebuilt or pulled under the same tag, a variable of the shell or of `.env`, and a different set of `-f` files.

## "Rootless Docker cannot use port 80"

By default, ports below 1024 are reserved. Use a higher port, or follow [Docker's guide](https://docs.docker.com/engine/security/rootless/troubleshoot/).
