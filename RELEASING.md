# Releasing

The version is a git tag, and nothing else has to change: Go puts the tag in
the command, and `m1 --version` prints it.

While mem1 is in 0.x, raise:

- the **minor** (0.1.0 to 0.2.0) when something that people or agents use
  changes or is added, or when `mem1.db` changes: an older `m1` cannot open it
  again
- the **patch** (0.1.0 to 0.1.1) for everything else

## Steps

1. Tag what is in `main`, once its nightly is out, which means that its tests passed on Linux:

   ```sh
   git fetch origin
   git tag v0.1.0 origin/main
   git push origin v0.1.0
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
as `nightly-0.1.1-0.20270101165555-dc868129f0aa`: what comes after 0.1.0, with
the date and the commit. `m1 --version` prints the same. Nobody has to do
anything, and only the 10 newest stay.

Homebrew needs nothing more: `--HEAD` builds `main`.
