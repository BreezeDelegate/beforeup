# Security

BeforeUp runs `docker` commands that read: `compose config`, `inspect`, `ps`, `diff`, `image inspect`, `volume inspect`, `network ls`, `network inspect`, `info`, `context inspect`. It also runs `ss`, `sysctl` or `netstat`. It changes nothing, connects to nothing else and collects nothing.

To compare a container with the file, it reads environment variables, which may hold secrets. They stay in memory. To compute a fingerprint, the resolved configuration is passed to `docker compose config` through standard input, never on the command line. Reports contain names, never values, host paths or raw error messages.

Access to Docker amounts to administrator rights on the machine. BeforeUp never asks for more than you already have.

## Report a vulnerability

Use [private vulnerability reporting](https://github.com/BreezeDelegate/beforeup/security/advisories/new). Please do not post secrets or real configurations in a public issue.
