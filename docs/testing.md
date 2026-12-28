# How it was tested

[`tests/oracle.py`](../tests/oracle.py) starts a small project, changes it, asks BeforeUp what `up` would do, runs the real `docker compose up -d`, then compares. It also checks that `up` really fails when BeforeUp reports a blocker, that BeforeUp changed nothing, and that nothing is left to do afterwards.

Results for 0.5.0, 60 changes and 8 blockers:

| System | Docker Engine | Compose | Result |
| --- | --- | --- | --- |
| Debian 13 server | 29.10.2 | 5.8.1, 2.40.3, 2.20.3 | all 68 |
| Linux in a container | 24, 27, 28, 29 | 2.29.1, 2.33.0, 2.40.3, 5.8.1, 2.24.7, 2.20.3 | the 60 changes |
| Rootless Docker | 29 | 5.8.1 | the 8 blockers |
| Windows 11, Docker Desktop | 29.9.3 | 5.7.0 | all 68 |

The binary was also started on ten Linux distributions, and the `.deb` installed and removed on Debian 13, Ubuntu 24.04 and Ubuntu 26.04. The arm64 binary was run with emulation, not on real ARM hardware.

The same comparison found two behaviors of Compose worth knowing:

- Services that `depends_on` a recreated service were recreated too before 2.29.4, then restarted, and are left alone since 2.35 unless `restart: true` is set. BeforeUp follows the version you have.
- In Compose 2, `docker compose config --hash` ignores the content of `env_file`. BeforeUp computes the fingerprint again from the resolved configuration.

False alarms about lost files were checked with twelve common images: nginx, Caddy, PostgreSQL, MariaDB, Redis, WordPress, Grafana, Uptime Kuma, RabbitMQ, Traefik, Python and Gitea.

## Known limits

- BeforeUp does not ask registries. With `pull_policy: always` or `build`, it says that the container may be recreated.
- It cannot know whether your application will work after the change.
- When a setting was removed, it sometimes knows that the container is recreated but not which setting is responsible. It says so.
- Port ranges are not checked. With a remote Docker, neither are ports and folders.
- Windows containers, Podman and Docker Desktop for macOS or Linux were not tested. There is no macOS download.
- Swarm (`docker stack deploy`) is a different tool and is not covered.
