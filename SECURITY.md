# Security

To report a vulnerability, use
[a private report](https://github.com/gustavofsantos/mem1/security/advisories/new).
Do not open an issue: issues are public.

Say what an attacker can do, how to reproduce it, and the output of `uname -a`
and `git rev-parse HEAD`. Use made-up memories, never your own.

Only the latest code in `main` receives fixes.

## What counts

- Another user of the computer reading or changing your memories
- Any network connection made by `m1`
- The text of a memory, a query or a draft in the log
- A memory that makes `m1` or your terminal run something

These are known, and the [README](README.md#privacy) says so: the files are not
encrypted, and programs that run as your user can read them.
