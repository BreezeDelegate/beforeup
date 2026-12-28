# Messages

## Actions

| Sign | JSON `action` | Meaning |
| --- | --- | --- |
| `+` | `create` | No container yet. |
| `~` | `recreate` | The container is removed and replaced. The reasons are listed below it. |
| `~` | `scale` | Only the number of containers changes. |
| `>` | `start` | The container exists but is stopped. `up` starts it again, one-off jobs included. |
| `>` | `restart` | The container is kept, but restarts with a service it depends on. |
| `=` | `unchanged` | Nothing happens. |
| `?` | `orphan` | The container is no longer in the file. `up` leaves it alone. |

## Blockers

`up` would fail, at least for that service. The exit code is 1.

| ID | Meaning |
| --- | --- |
| `PORT_USED_BY_OTHER` | Another container publishes this port. A warning when the overlap is only between IPv4 and IPv6. |
| `PORT_IN_USE` | A program on the machine uses this port. A warning when the addresses may not overlap. |
| `PORT_COLLISION` | Two services of the file publish the same port. |
| `PORT_HELD_BY_ORPHAN` | A container of a service removed from the file still holds the port. |
| `BIND_MISSING` | A mounted file or folder does not exist. A warning when Docker would create an empty folder instead. |
| `EXTERNAL_NETWORK_MISSING`, `EXTERNAL_VOLUME_MISSING` | Declared as external, but absent. |
| `CONTAINER_NAME_TAKEN` | `container_name` belongs to another container. |
| `COMPOSE`, `DAEMON`, `BASELINE_UNKNOWN`, `WINDOWS_ENGINE_UNSUPPORTED` | The project or Docker could not be read. The plan stops there. |
| `TOO_SLOW` | Docker did not answer within 60 seconds, so the result is incomplete. |

## Warnings about data

| ID | Meaning |
| --- | --- |
| `FILES_LOST` | Files were written inside a container that is going to be removed, outside any volume. Temporary files, caches and logs are left out. |
| `MOUNT_SOURCE_CHANGED` | A folder of the container will come from another volume or path. |
| `MOUNT_REMOVED` | A folder is no longer mounted. |
| `VOLUME_REDEFINED` | The driver or options of a volume changed. Compose will offer to delete it. |
| `OTHER_PROJECT_NAME` | This folder already runs under another project name. `up` would start a second copy with empty volumes. |
| `FILES_UNKNOWN` | The files of the container could not be listed. |

## Other warnings

| ID | Meaning |
| --- | --- |
| `VARIABLE_UNSET` | The file uses a variable that has no value. |
| `ENV_FILE_UNRESOLVED` | Some 2.24 versions of Compose do not say what `env_file` contains. |
| `PORT_MOVED` | A port moves from one service to another in the same `up`. |
| `PORT_RANGE`, `PORT_OWNERS_UNKNOWN`, `SOCKETS`, `DESKTOP_VM`, `CONTEXT` | Some ports or folders could not be checked. |
| `PORT_DUAL_STACK_UNCERTAIN` | Two services share a port, one on IPv4 and one on IPv6. |
| `ROOTLESS_LOW_PORT`, `ROOTLESS_BIND_UNVERIFIED` | Rootless Docker may lack the necessary rights. |
| `BUILD_CONTEXT_MISSING`, `BUILD_CONTEXT_INVALID`, `BUILD_CONTEXT_UNKNOWN`, `BIND_UNKNOWN` | A folder is missing or could not be read. |
| `DISK_LOW`, `DISK_UNKNOWN` | Free space on Docker's disk, on Linux. |

`beforeup check` adds `SECURITY_*` warnings: privileged mode, powerful capabilities, disabled confinement, the Docker socket, and host network, PID or IPC. They point at settings worth a second look. BeforeUp is not a vulnerability scanner.
