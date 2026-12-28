<img src="assets/readme-banner.webp" alt="BeforeUp: Docker Compose checks before deployment" width="100%">

<p align="center">
  <a href="https://github.com/BreezeDelegate/beforeup/releases/latest"><img alt="Latest stable release" src="https://img.shields.io/github/v/release/BreezeDelegate/beforeup?label=stable%20release" /></a>
  <img alt="MIT license" src="https://img.shields.io/github/license/BreezeDelegate/beforeup" />
</p>

[Français](README.fr.md)

`docker compose config` tells you that a Compose file is valid. It does not tell you that a port is already taken, that a mounted folder is missing, or that your next `up` will change a volume. BeforeUp does, before you deploy.

It is a small command-line tool with two commands. Both only read: they never start, stop, pull, build or change anything.

- `beforeup check` looks at the machine: busy ports, missing folders, Docker access, free disk space, and risky settings such as privileged mode.
- `beforeup compare` does the same, then compares your file with the containers already running: ports, mounts, environment and images.

## Example

The site is running. I changed a port, a folder and a variable in its Compose file:

```text
$ beforeup compare -f compose.yaml
BeforeUp / shop

PASS    COMPOSE         Docker Compose configuration is valid.
WARNING ENV_CHANGED     1 declared environment setting(s) differ from the running container.
        Service: web
WARNING PORT_ADDED      Proposed published port is not used by the running service: 127.0.0.1:18081/tcp
        Service: web
WARNING MOUNT_SOURCE_CHANGED 1 proposed data mount source(s) differ from the running service.
        Service: web
```

*Shortened: the real report also gives a next step for each warning.*

Here is `check` on a file that Compose accepts, with a busy port and a missing folder ([MP4](assets/demo-preflight.mp4)):

![Terminal: Docker Compose accepts the file, then BeforeUp reports a busy port and a missing folder](assets/demo-preflight.gif)

## Install

You need Linux, Docker with Compose v2, and `ss` (package `iproute2`).

**Debian or Ubuntu, amd64.** Download `beforeup_0.4.6_amd64.deb` and `SHA256SUMS` from the [v0.4.6 release](https://github.com/BreezeDelegate/beforeup/releases/tag/v0.4.6), then:

```sh
sha256sum -c SHA256SUMS --ignore-missing
sudo apt install ./beforeup_0.4.6_amd64.deb
```

**Other Linux systems.** The same page has `amd64` and `arm64` archives. With Go 1.24 or newer you can also build it yourself:

```sh
git clone https://github.com/BreezeDelegate/beforeup.git
cd beforeup
go build -o beforeup .
```

**Windows.** An [experimental build](docs/windows-preview.md) exists for Docker Desktop with Linux containers. It does not check the ports, folders or disk of the machine.

More details: [installation](docs/install.md), [tested systems](docs/platform-support.md).

## Use

Run it in the folder of your Compose project:

```sh
beforeup check
beforeup compare
beforeup check -f compose.yaml -f override.yaml --env-file staging.env --profile debug
beforeup compare --strict --format json
```

`-f`, `--env-file` and `--profile` work as in Docker Compose and can be repeated. BeforeUp warns below 2 GiB of free disk space; change this with `--min-free-gib N`, or use `0` to turn it off.

A **blocker** will stop the deployment. A **warning** needs a look, but may be normal. The [findings reference](docs/findings.md) explains each one.

| Exit code | Meaning |
| --- | --- |
| `0` | No blocker. There may be warnings. |
| `1` | At least one blocker, or one warning with `--strict`. |
| `2` | The project could not be read, or the command is wrong. |

For automated deployments, see the [CI guide](docs/ci.md).

## Limits

- A clean report does not guarantee a successful deployment. BeforeUp cannot know whether an image will download or whether your application will work.
- `compare` only sees running containers. It does not look at commands, networks or remote images, and it skips services with several replicas.
- Port ranges are not checked.
- With a remote Docker or Docker Desktop, the ports, folders and disk of the machine are not checked.
- Rootless Docker, SELinux and IPv6 are only partly tested.
- The security warnings point at settings worth reviewing. BeforeUp is not a vulnerability scanner.

Reports never contain environment values or the paths of your mounted folders. Details are in the [security notes](SECURITY.md).

## Help and contributing

[Common Docker Compose problems](docs/common-issues.md) shows real cases, including those Docker already solves by itself. If BeforeUp gives you a wrong warning, please [open an issue](https://github.com/BreezeDelegate/beforeup/issues) with a small example, without passwords or private data. See also [CONTRIBUTING.md](CONTRIBUTING.md).

[MIT license](LICENSE). Made by [BreezeDelegate](https://github.com/BreezeDelegate); professional work at [vitrine.bar](https://vitrine.bar/).
