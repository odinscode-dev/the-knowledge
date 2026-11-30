# Help improve The Knowledge

Tried TK and got stuck? Found a confusing sentence? Have an example that would help
someone get started? We'd like to hear about it.

- **Report a problem.** Tell us what you tried, what happened, and what you expected.
  If you know your TK version, include it.
- **Share an idea.** Tell us what you wanted to do with TK and where you got stuck.
- **Fix something small.** A typo, a clearer example, or a translation correction can
  go straight into a pull request. For a larger change, start with an issue so we can
  talk through the approach before you spend time on it.

[Open an issue](https://github.com/odinscode-dev/the-knowledge/issues/new) ·
[Browse existing issues](https://github.com/odinscode-dev/the-knowledge/issues)

## Open a pull request

Start from `main`, keep your change focused, and tell us why it helps and how you
checked it. For code changes, run the checks for the part you touched.

| If you changed… | Run… |
| --- | --- |
| Go backend | `go test ./...` and `go vet ./...` in `backend/` |
| Angular front end | `pnpm test` and `pnpm check` in `frontend/` |
| Documentation | Read the rendered diff and follow any links you changed |

See the [development guide](docs/DEVELOPMENT.md#building-and-testing) for setup and
the full check suite. Use English for code and documentation. In TypeScript, use
Valibot for external data and avoid `any` and type assertions. If you add a
dependency, use a permissive license (MIT, BSD, Apache 2.0, or ISC) and name it
in the PR.

## Before your first pull request

Read the [Contributor License Agreement](CLA.md). It applies to material you submit
for inclusion in TK. You keep your copyright. The agreement lets the maintainer also
distribute your contribution on other terms, including proprietary and commercial licenses.
Accepted contributions remain publicly available under TK's noncommercial license.

To sign, add this comment to your first pull request:

> I have read the CLA Document and I hereby sign the CLA

Ordinary bug reports and feedback are welcome without signing. For a security issue,
[contact the maintainer by email](mailto:vitali.wottschel@outlook.com) so it can be
handled privately.
