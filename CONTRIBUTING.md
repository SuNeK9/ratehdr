# Contributing

Bug reports and PRs are welcome. Small focused PRs are easiest to review.

## Before you start

- For a new header scheme or a behavior change, open an issue first so we can agree on the shape.
- Issues labeled `good first issue` are small and have the relevant code and docs linked.
- Please link the API's official docs for any header you add or change. Blog posts and SDK source
  are fine as extra context, but the docs are what the parser follows.

## Running the checks

Go 1.22 is the oldest supported version. CI runs vet, the race tests and a short fuzz run; please
also run gofmt:

```sh
gofmt -l .
go vet ./...
go test -race -count=1 ./...
go test -run='^$' -fuzz=FuzzParse -fuzztime=30s .
```

Add a test for every header form you touch, using real header values from the docs where you can.
If a fuzz run finds a crash, commit the file it writes under `testdata/fuzz` with your fix.

## Other ports

The same parser exists for [TypeScript](https://github.com/happyx94/ratehdr-js) and
[Swift](https://github.com/happyx94/ratehdr-swift). You don't need to port your change. If it
changes what gets parsed, say so in the PR and I'll carry it over so the ports keep giving the same
answers.

## Releases

Add a line for your change at the top of `CHANGELOG.md` under an `Unreleased` heading. Releases
are tagged from `main`.

## Security

Please report security problems privately, as described in [SECURITY.md](SECURITY.md).
