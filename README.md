# Ardents Network

Ardents connects a local Application to a Service through an authenticated,
Endpoint-selected Route. The closed Alpha candidate uses Target Links and one
bidirectional byte stream for all files. The [product scope](docs/product/scope.md)
defines the Ubuntu journey, selected Carriers and limits of installed evidence.
Component tests establish no anonymity, availability or public support claim.

## Start here

From the repository root, inspect the checkout and local tools before editing.

```sh
python3 scripts/dev.py context
python3 scripts/dev.py doctor
```

Use `python` on Windows. The helper leaves the shell and Git index unchanged.
See [local setup](CONTRIBUTING.md#local-setup) for missing tools and base refs.

| Goal | Entry point |
|---|---|
| Resume an assignment | [Repository rules](AGENTS.md) and [execution workflow](docs/development/agent-execution.md). Add `--issue NUMBER` to `context` for GitHub. |
| Understand product behavior | [Current owners](docs/README.md), [threat model](docs/security/threat-model.md) and [glossary](CONTEXT.md) |
| Find a domain and its consumers | `python3 scripts/dev.py domain admission` or `domain --help` |
| Plan and run local tests | `python3 scripts/dev.py make affected` then `python3 scripts/dev.py make affected-test` |
| Prepare integration | [Change workflow](CONTRIBUTING.md) and [required checks](docs/development/testing.md#ordinary-checks) |

GitHub [C0](https://github.com/dianabuilds/ardents-network/milestone/1) records
selected work. [Current ADRs](docs/adr/README.md) record surviving decisions.
Use [historical evidence](docs/README.md#decisions-evidence-and-execution)
only for named provenance.

## License

[MIT](LICENSE)
