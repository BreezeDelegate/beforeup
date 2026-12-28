# Changelog

## 0.5.0

BeforeUp now answers one question: what will `docker compose up` do?

- `beforeup` lists every service with what happens to it (created, recreated, started, unchanged, left over) and why, by name: variables, ports, volumes, image, command, networks and more. It uses the fingerprints of Compose itself, so an unchanged project gives no false alarm.
- It warns about data: files written inside a container that is going to be replaced, a service that moves to another volume, a volume Compose would offer to erase, a renamed project that would start again with empty volumes.
- A problem that makes `up` fail is now a blocker, so `beforeup && docker compose up -d` stops in time. New ones: missing external network or volume, container name already taken, port held by a removed service.
- Services with several replicas, stopped containers and services that share a network are now covered.
- Windows with Docker Desktop is supported: ports and folders are checked there too.
- Variables without a value are listed.
- An installation script for Linux.

Changes to know about:

- `beforeup compare` still works and is the same as `beforeup`. Its output and the JSON are different from 0.4: there is a new `services` list, and several IDs changed.
- Names of variables and labels are now shown. Values still never are.
- Security advice is only in `beforeup check`.

Fixed since 0.4.6:

- False warnings about dollar signs, `secrets` and `configs` files, volumes created by an image, UDP ports, port `0`, `docker compose run` containers, `github.com/...` build contexts and IPv6 loopback listeners.
- Services enabled by `COMPOSE_PROFILES` in `.env` were skipped.
- The time limit did not apply to the Compose plugin.

## 0.4.6 (Linux stable, Windows amd64 experimental)

- Add read-only, warning-only checks for selected high-risk resolved Docker Compose settings: privileged mode, sensitive capabilities, disabled confinement, Docker socket bind sources and host namespaces.
- Run these static checks for active-profile services in both `check` and `compare`, even when host probes are skipped. Preserve redaction, conservative severity and `--strict` exit behavior.
- Add regression coverage for safe controls, profile selection, remote Docker contexts, warning order and report privacy.
- Include a separately labeled experimental Windows amd64 ZIP in the Linux stable release assets; Windows Desktop host probes remain excluded.
- Revalidate the native Windows executable with Docker Desktop Linux Engine, profile and secret-redaction checks, and an isolated running-container comparison. Linux amd64 Debian installation and removal were also exercised on a network-isolated Ubuntu 26.04 fixture.

## 0.4.5-preview.1 (Windows Desktop experimental preview)

- Add a native Windows amd64 preview for Docker Desktop Linux Engine with read-only Compose checks and running-state comparisons.
- Detect published-port collisions among selected Compose services while skipping unverified Windows workstation socket, mount-path and Linux VM disk checks.
- Keep Windows-container mode and remote-context host inspection unsupported; preserve Linux diagnostics and redact private environment and mount details.
- Validate native Windows tests and disposable Docker Desktop projects, Linux regression tests, and a checksummed portable Windows ZIP. This is not a stable Windows release.

## 0.4.4

- Warn about three verified Compose runtime configuration risks across four independently tested Compose versions (5.5.0, 5.5.1, 5.6.0 and 5.6.1): overridden restart behavior, invalid retry limits and unsupported per-replica startup hooks.
- Preserve warning severity and opt-in strict exits; add regression, privacy, profile and 56 native Compose CLI fixture checks. Fix the make check formatter gate to fail when gofmt is unavailable or fails. No new distribution or Docker Engine compatibility claims.

## 0.4.3

- First stable release for the documented native Linux Docker Engine scope, using the validated 0.4.3 preview feature set.
- Publish versioned Linux amd64/arm64 archives, Debian packages and checksums. Specialist Docker environments remain explicitly unverified.

## 0.4.3-preview.1

- Report `BUILD_CONTEXT_INVALID` when a local build context is a regular file instead of a directory.
- Sort added and removed published-port diagnostics for reproducible text and JSON results.
- Report `PORT_OWNERS_UNKNOWN` instead of claiming ports are clear when Docker's ownership lookup fails.
- Add regression tests and complete a repository-wide code, documentation, packaging and script audit.


## 0.4.2-preview.1

- Warn about missing local Compose build contexts even when Docker Compose config validation succeeds; remote Git contexts are excluded.
- Check six publicly available Docker Compose examples without launching their full applications.
- Verify a full disposable Compose startup/comparison cycle with a changed environment value and bind mount, using an opt-in integration script.
- Document a real non-root container write denial and the rootless cgroup limitation without claiming full rootless support.


## 0.4.1-preview.1

- Keep unrelated running-service comparisons when a scaled service is present, including orphaned replicas.
- Avoid needless Docker inspections for services with multiple running containers.
- Prevent mount target paths from appearing in reports, and summarize mount changes by service.
- Keep orphan findings in deterministic order for stable machine-readable output.
- Make `make check` non-mutating and keep the roadmap focused on unfinished work.


## 0.4.0-preview.1

- Skip workstation-side socket, filesystem and disk probes when Docker Desktop for Linux uses a VM.
- Warn about rootless Docker low host ports and unverified bind-mount UID/GID mapping, without claiming certain failure.
- Mark potentially overlapping IPv4/IPv6 wildcard bindings as uncertain rather than definite collisions.
- Add optional `--strict` exit behavior for CI; finding levels remain unchanged.
- Round the README banner corners with a small transparent WebP mask.
- Add regression tests and read-only IPv6 listener, dual-stack, CI and isolated rootless daemon checks.
- Preserve confirmed collisions when two services publish the same host port with default IP bindings.


## 0.3.3-preview.1

- Keep comparing unrelated services when a Compose service has multiple running replicas.
- Report the skipped service explicitly instead of returning an opaque project-wide unknown.
- Add an isolated real-Docker integration test for replicas and a second running service.


## 0.3.2-preview.2

- Use GitHub-compatible Debian package filenames so downloaded SHA-256 manifests verify correctly.
- Package Linux amd64 and arm64 binaries as native Debian packages, without installer scripts or privilege changes.
- Add reproducible install/remove checks on Debian 13 and Ubuntu 24.04/26.04.
- Document executable smoke tests on ten Linux distribution base images, distinctly from full host integration.

## 0.3.1-preview.1

- Detect when a local image tag points to a different image ID than the running container.
- Cover unchanged tags, locally updated images and unavailable image IDs with regressions.
- Update troubleshooting guidance for Compose image pulls and no-pull checks.

## 0.3.0-preview.1

- Compare declared environment settings against running container values without printing names or secrets.
- Identify changes to image references, without claiming to detect digest changes.
- Warn when a running service disappears from the proposed resolved Compose model.
- Preserve explicit unknown results when Docker metadata cannot be inspected.
- Document common Docker Compose problems and safe native workarounds.


## 0.2.0-preview.1

- Compare proposed Compose port bindings and data mounts against the running service.
- Identify when a published host port belongs to the current service or another Docker project, including host-address changes.
- Recognize Compose-generated named volume identifiers to avoid spurious migration warnings.
- Suppress potentially sensitive resolved bind-source paths in diagnostic reports.
- Treat projects with no selected active profiles as a valid, empty selection.
- Validate host-side diagnosis on synthetic fixtures and running projects without changing services.

## 0.1.0 (preview)

- First Linux CLI for checking a Docker Compose project against the current host.
- Port listeners and collisions, bind sources, Docker access and disk headroom.
- JSON output and stable finding IDs.
- Explicit warning behavior for remote Docker contexts and uncertain host state.

This is an early version; compatibility and false-positive behavior need independent testing.
