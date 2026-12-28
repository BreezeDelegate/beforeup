<img src="assets/readme-banner.webp" alt="BeforeUp" width="100%">

[Français](README.fr.md)

**See what `docker compose up` will do before you run it: what changes, why, and what you would lose.**

![BeforeUp in a terminal](assets/demo.gif)

You edit a Compose file, run `docker compose up -d`, and some containers are recreated. Compose does not say why. It also does not say that the new database volume is empty, or that the photos uploaded inside the container are gone.

BeforeUp tells you first:

```text
$ beforeup
docker compose up would do this for shop:

  ~ app    will be recreated
      environment  API_URL changed
  = cache  stays as it is
  ~ db     will be recreated
      volumes      /var/lib/postgresql/data: volume shop_pgdata -> shop_db-data

WARNING  app: 3 files written inside the container will be lost: /app/uploads (3).
         To keep them, copy them out with docker cp, then mount a volume there.
WARNING  db: /var/lib/postgresql/data will use volume shop_db-data instead. The new container will not see the current files.
         The old data stays on the machine. Copy it over if the service needs it.

2 to recreate, 1 unchanged. 2 warnings. Nothing was changed.
```

It also finds what would make `up` fail: a port already in use and by whom, a missing external network, a container name already taken, a missing folder.

It only reads. It never starts, stops, pulls, builds or deletes anything, and never prints the values of your variables.

## Install

**Linux** (amd64 or arm64):

```sh
curl -fsSL https://raw.githubusercontent.com/BreezeDelegate/beforeup/main/install.sh | sh
```

The [script](install.sh) downloads the latest release, verifies its checksum and puts one file in `~/.local/bin`. There are also `.deb` packages.

**Windows** with Docker Desktop: download the zip from the [latest release](https://github.com/BreezeDelegate/beforeup/releases/latest) and put `beforeup.exe` in a folder of your `PATH`.

**From source**, with Go 1.24 or newer: `go install github.com/BreezeDelegate/beforeup@latest`

You need Docker Compose 2.20 or newer.

## Use

Run it in the folder of your project. Options are the same as for Docker Compose:

```sh
beforeup
beforeup -f compose.yaml -f prod.yaml --env-file prod.env --profile debug
```

To deploy only when nothing blocks:

```sh
beforeup && docker compose up -d
```

`beforeup check` looks at the file and the machine only, and adds advice about risky settings such as privileged mode. `--format json` is for scripts, `--strict` also stops on warnings. See [all messages](docs/findings.md) and [use in a pipeline](docs/ci.md).

## What about `docker compose up --dry-run`?

It lists what Compose would do, and it is a good command. For the example above it prints `Container shop-db-1 Recreate`, without a reason and without a word about the empty volume. BeforeUp answers those two questions.

## Can I trust it?

BeforeUp does not guess whether a container is up to date: it asks Compose for the same fingerprint Compose uses itself. A [test script](tests/oracle.py) then compares its answers with the real `docker compose up` in 68 situations. [How it was tested](docs/testing.md) lists the versions, systems and known limits.

If it is wrong for your project, please [open an issue](https://github.com/BreezeDelegate/beforeup/issues) with a small example, without passwords.

[MIT license](LICENSE)
