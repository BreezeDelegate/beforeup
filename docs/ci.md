# Use in a pipeline

Run BeforeUp on the machine that hosts the project, with the same options as `docker compose up`. On another machine it would describe that other machine.

```sh
beforeup -f compose.yaml && docker compose -f compose.yaml up -d
```

| Exit code | Meaning |
| --- | --- |
| `0` | No blocker. There may be warnings. |
| `1` | At least one blocker, or one warning with `--strict`. |
| `2` | The project or Docker could not be read, or the command is wrong. |

`--strict` is useful when nobody reads the output: the pipeline stops before data is lost.

With `--format json`:

```json
{
  "project": "shop",
  "services": [
    {
      "name": "app",
      "action": "recreate",
      "changes": [{ "field": "environment", "detail": "API_URL changed" }]
    }
  ],
  "findings": [
    { "id": "FILES_LOST", "level": "warning", "service": "app", "message": "...", "advice": "..." }
  ],
  "summary": { "blockers": 0, "warnings": 1, "passed": 3, "actions": { "recreate": 1 } }
}
```

`level` is `blocker`, `warning` or `pass`. The [messages](findings.md) page lists the `id` and `action` values. The text of the messages may change between versions.

Reports contain the names of variables, services and volumes, but never values or paths of the host. Do not give untrusted pull requests access to a Docker socket: it amounts to administrator rights.
