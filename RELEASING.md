# Releasing

The version is a git tag, and nothing else has to change: Go puts the tag in
the command, and `m1 --version` prints it.

Raise the first of these that fits what is in `main` since the last version:

- the **major** (1.4.2 to 2.0.0) when something that people or agents already
  use stops working as it did: a command, an option, a key, or output that
  agents read
- the **minor** (1.4.2 to 1.5.0) when something is added, or when `mem1.db`
  changes: it is updated by itself, but an older `m1` cannot open it again
- the **patch** (1.4.2 to 1.4.3) for everything else

From 2.0.0 on, Go wants the major in the name of the module: first change it in
`go.mod` and in the imports to `github.com/gustavofsantos/mem1/v2`. Without
that, the release stops before the draft.

## Steps

1. Tag what is in `main`, once its nightly is out, which means that its tests passed on Linux:

   ```sh
   git fetch origin
   git tag v1.1.0 origin/main
   git push origin v1.1.0
   ```

2. [CI](.github/workflows/ci.yml) runs the tests on Linux and macOS, builds the
   archives for macOS and Linux, signs where they came from, and leaves a draft
   in [Releases](https://github.com/gustavofsantos/mem1/releases). Its notes are
   the titles of the pull requests: say at the top what changes for who uses
   mem1, and whether `mem1.db` changes. Then publish it.

3. Update the Homebrew formula. This checks the signature, installs the new
   version on macOS and Linux, and only then changes the formula:

   ```sh
   gh workflow run mem1.yml -R gustavofsantos/homebrew-tap
   ```

A tag never moves, and a published release never changes. If something is wrong,
fix it in `main` and release the next number.

To see the archives of the current commit: `make dist`.

## Nightlies

Each change to `main` that passes the tests is published as a pre-release, such
as `nightly-1.0.1-0.20270101165555-dc868129f0aa`: what comes after 1.0.0, with
the date and the commit. `m1 --version` prints the same. Nobody has to do
anything, and only the 10 newest stay.

Homebrew needs nothing more: `--HEAD` builds `main`.
