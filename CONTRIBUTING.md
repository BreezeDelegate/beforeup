# Contributing

The most useful contribution is a project where BeforeUp is wrong. Open an issue with a small Compose file, the output of `beforeup`, what `docker compose up -d` really did, and `docker compose version`. Never include passwords or a real `.env`.

To work on the code, with Go 1.24 or newer:

```sh
make check
make build
python3 tests/oracle.py --binary ./beforeup
```

The last command starts and removes small throwaway projects named `bu-oracle-*` on your Docker. `--only text` runs part of the scenarios. [AGENTS.md](AGENTS.md) has the few rules of the project.
