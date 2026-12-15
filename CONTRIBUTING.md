# Contributing

Thanks for helping. Issues and pull requests are welcome.

## Contributor licence agreement

sparekey is licensed under AGPL-3.0-only. Before a contribution can be merged, you sign a contributor licence agreement (CLA) that lets the maintainer, Dmitrii Menshikov, relicense it, including under commercial terms. You keep the copyright in your contribution.

The CLA process is not set up yet. Until it is, pull requests can be reviewed but not merged.

## Before you open a pull request

- `go vet ./...` and `go test ./...` pass, and `gofmt -l .` prints nothing.
- Add a line under "Unreleased" in CHANGELOG.md for anything users or agents will notice. Mark it **Breaking** if it is (see Versioning in the README).
- Security fixes come with a regression test. Report vulnerabilities to the maintainer privately, not in a public issue.
