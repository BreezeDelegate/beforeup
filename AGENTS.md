# Rules for this project

BeforeUp predicts what `docker compose up -d` will do, why, and what will be lost. Every feature must serve one of these questions.

- Read only. Never run `up`, `down`, `pull`, `build` or any command that changes Docker.
- Never print values of environment variables or labels, commands, host paths, or raw errors from Docker and Compose. Names of variables, services, networks and volumes are fine.
- Compose decides. Use its configuration and its hashes rather than reimplementing its rules. Where its behavior depends on the version, cite the version.
- A blocker means `up` fails. If that is not certain, it is a warning. If BeforeUp does not know, it says so.
- A new rule needs a scenario in `tests/oracle.py`, checked against the real command, and a unit test.
- Standard library only.
- Short, plain English in messages. Keep README.fr.md aligned with README.md.
- No claim about tests, users or systems without evidence.
- Commits use the owner's GitHub noreply address. No contact email in public files.
