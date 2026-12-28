# Findings reference

Every line of a BeforeUp report has a stable ID. The same IDs are used in the JSON output.

| Finding | What it means |
| --- | --- |
| `COMPOSE` | The Compose configuration was resolved successfully |
| `DAEMON` | Docker Engine is reachable by the current account |
| `SECURITY_PRIVILEGED` | Privileged container mode requested by a selected service (warning) |
| `SECURITY_CAPABILITIES` | `cap_add` contains high-impact Linux capabilities such as `SYS_ADMIN` or `NET_ADMIN` (warning) |
| `SECURITY_CONFINEMENT` | Seccomp, AppArmor or SELinux labeling is explicitly disabled (warning) |
| `SECURITY_DOCKER_SOCKET` | A bind source named `docker.sock` may grant Docker API access, even when mounted read-only (warning) |
| `SECURITY_HOST_NETWORK` | Host network isolation is bypassed (warning) |
| `SECURITY_HOST_PID` | Host processes are visible through a shared PID namespace (warning) |
| `SECURITY_HOST_IPC` | Host interprocess communication is shared (warning) |
| `RESTART_POLICY_OVERRIDDEN` | On verified Compose 5.5.0, 5.5.1, 5.6.0 and 5.6.1, an incomplete deploy policy can silently replace an explicit service restart policy (warning) |
| `RESTART_POLICY_INVALID` | On those versions, a positive `max_attempts` without `condition: on-failure` can prevent container creation (warning) |
| `PRE_START_REPLICA_UNSUPPORTED` | On independently tested Compose 5.5.0, 5.5.1, 5.6.0 and 5.6.1, `pre_start.per_replica: true` passes config validation but is rejected at startup (warning) |
| `PORT_IN_USE` | A requested TCP/UDP host port has an unassigned listener |
| `PORT_OWNED_BY_SERVICE` | The running version of this service already owns its published port |
| `PORT_BINDING_CHANGED` | The running service uses the requested port on a different host address |
| `PORT_USED_BY_OTHER` | Another Docker service publishes the requested port |
| `PORT_COLLISION` | Two services in the same project have a confirmed host-port collision |
| `PORT_DUAL_STACK_UNCERTAIN` | IPv4/IPv6 bindings may conflict, depending on host dual-stack policy |
| `ROOTLESS_LOW_PORT` | A rootless Docker host port below 1024 may need additional permissions |
| `ROOTLESS_BIND_UNVERIFIED` | Existing bind sources may still fail due to rootless UID/GID mapping |
| `DESKTOP_VM` | Docker Desktop on Linux uses a VM; local host probes are skipped |
| `PORT_RANGE` | The published port is a range, so BeforeUp did not check it |
| `PORT_OWNERS_UNKNOWN` | Docker could not tell which container uses a requested port |
| `BUILD_CONTEXT_MISSING` / `BUILD_CONTEXT_INVALID` | A local build folder is absent, or is not a folder |
| `BIND_MISSING` | A local bind source is absent; an explicitly non-creatable path blocks startup |
| `DISK_LOW` | The filesystem holding Docker's data has less free space than the configured threshold |
| `CONTEXT` | A remote Docker endpoint prevents meaningful local host checks |
| `ENV_CHANGED` | Declared container environment differs from running settings, with no values printed |
| `IMAGE_REFERENCE_CHANGED` | Proposed image reference differs from running container reference |
| `LOCAL_IMAGE_UPDATED` | A locally available image with the same tag now differs from the running container image |
| `SERVICE_NEW` | A service in the file has no running container |
| `NO_RUNNING_STACK` / `BASELINE_UNKNOWN` | There was nothing to compare with, or Docker could not be read |
| `REPLICAS_UNSUPPORTED` | Several replicas are running; this service was not compared |
| `RUNNING_MATCH` | No difference was found in what `compare` inspects |
| `SERVICE_ABSENT_FROM_PROPOSAL` | Running service missing from proposed resolved model; may remain as an orphan |
| `PORT_ADDED` / `PORT_REMOVED` | A proposed deployment changes a published host port |
| `MOUNT_REMOVED` / `MOUNT_SOURCE_CHANGED` | A mounted data path or its source changes |
| `NO_ACTIVE_SERVICES` | No services are selected by the current Compose profiles |

## Notes

The `SECURITY_*` warnings inspect only selected services in Docker Compose's resolved configuration. They run in both `check` and `compare`, including when remote or Docker Desktop contexts prevent host probing. They indicate declarations worth reviewing, not confirmed vulnerabilities. The Docker-socket check recognizes a bind-source filename; it does not verify that the path contains a live socket. These warnings retain their severity even with `--strict`, which changes only the exit status.

Bind source paths are deliberately omitted from reports, because environment interpolation can place sensitive values in them. A missing bind source using legacy short syntax is a warning, not necessarily a failure: Docker may create a new empty directory. A port in use is also a warning. An already-running Compose stack can legitimately own its own published port.

The `RESTART_POLICY_*` and `PRE_START_REPLICA_UNSUPPORTED` warnings are enabled only for **Docker Compose 5.5.0, 5.5.1, 5.6.0 and 5.6.1**, independently reproduced with Docker Engine 29.8.1 on native Debian 13. Other Compose versions are not classified by these checks until tested; their absence is not proof of compatibility. These warnings do not run containers or change restart settings. For suspected restart-policy problems, compare `docker compose config` with the container's `HostConfig.RestartPolicy` via `docker inspect` on an isolated deployment. Removing `per_replica` changes hook semantics and is not a universal fix.

The default disk warning threshold is 2 GiB. Change it with `--min-free-gib N`, or use zero to disable that check. The warning concerns available headroom, not the space your images will actually need.

For rootless Docker, BeforeUp does not assume that an existing host bind source can be accessed by the container. Privileged host ports may be allowed through system or RootlessKit settings; those cases remain **warnings, never confirmed blockers**. On Docker Desktop for Linux, local socket, bind-source and disk checks are skipped because Docker Engine runs inside a VM. Container-metadata comparison can still run.

For CI/CD on the target Linux host, see the [preflight pipeline guide](ci.md) and its [reproducible exit-code test](../tests/ci_contract.py).

`compare` leaves out one-off containers started with `docker compose run`, and anonymous volumes that an image creates by itself. Files behind Compose `secrets` and `configs` are compared like other bind mounts.
