# Contributing

## Where code may come from

Velocity consists of two parts. Its API is under MIT, and Burrow uses it as it is. Its proxy, everything in `com.velocitypowered.proxy`, is under the GPL, and so are its natives (crumple). Burrow is under MIT. Therefore:

- **Do not read, decompile, copy or translate the implementation of Velocity's proxy for a change here.** Not the current one, not an old one, not a fork of it.
- The same holds for Minecraft, and for Gate: it says itself that parts of it are a direct port of Velocity.
- You may use: the source and the documentation of `velocity-api`, docs.papermc.io, the protocol pages of minecraft.wiki, what a running Velocity does when you look at it from outside, and the bare names and descriptors of classes, methods and fields. Code of plugins stays under its own licence: learn what it asks for, do not copy it.
- Names of the inside that we offer to plugins go into `host/names/names.tsv`, with the plugin in which you have seen them.
- This holds for coding agents too. They have read a lot. If a passage may come from memory of such code, throw it away and write it anew from the documentation or from a recording.

We cannot take changes that were made in another way.

## Changes

Small fixes can go straight into a pull request. For anything larger, open an issue first, so that nobody works on the same thing. Decisions are in [docs/architecture.md](docs/architecture.md); a change of a decision changes that file too.

- A fix comes with a test that fails without it.
- Every pull request becomes one commit on `main`. Its title is the subject of that commit: [Conventional Commits](https://www.conventionalcommits.org), less than 72 characters, and written for an owner: `fix(switch): keep the boss bar of a plugin`.
- `main` takes pull requests when the check `ok` is green. It waits for all other jobs, so a new job has to be added to its list in `ci.yml`.
- Code that is copied from Gopher has a file `UPSTREAM` in its folder with the path, the commit, and what was changed.

Building needs Go 1.26:

```sh
go vet ./...
go test ./...
```

The [test of the package borders](internal/arch/arch_test.go) fails for a package that it does not know. Add it there and in the architecture document.
