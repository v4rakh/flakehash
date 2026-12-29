# flakehash

`flakehash` patches stale Nix fixed-output-derivation hashes (`vendorHash`,
`npmDepsHash`, `pnpmDeps.hash`, ...) after an upstream manifest changes. It
builds a target, extracts the `specified`/`got` hash from the resulting Nix
error, patches it into the file, and rebuilds — repeating per target until
the build succeeds or it gives up.

When a stale hash still points at a valid store path, Nix reuses the old
dependencies instead of fetching, so the build fails without reporting a
mismatch at all (for example pnpm's `ERR_PNPM_NO_OFFLINE_TARBALL`).
`flakehash` then re-runs the fixed-output derivations your files pin with
`--rebuild`, which forces the fetch and produces the real mismatch.

## Usage

```bash
flakehash [--file flake.nix] [--max-iterations 10] <target> [target...]
```

| Flag               | Default     | Description                     |
| ------------------ | ----------- | ------------------------------- |
| `--file`           | `flake.nix` | Nix file to patch; repeatable   |
| `--max-iterations` | `10`        | Max rebuild attempts per target |
| `--version`        | —           | Print version and exit          |

Each target is a flake attribute passed straight to `nix build` (e.g. `.#default`).

```bash
$ flakehash .#default
.#default: sha256-oldHash... -> sha256-newHash...
```

## Installation

### Nix

```bash
nix build git+https://git.myservermanager.com/varakh/flakehash
```

Or import the Nix package:

```nix
{ inputs, pkgs, ... }:
{
  environment.systemPackages = [ inputs.flakehash.packages.${pkgs.stdenv.hostPlatform.system}.default ];

  # or, for home-manager: home.packages = [ ... ];
}
```

### Go

```bash
go install git.myservermanager.com/varakh/flakehash/cmd/flakehash@latest
```

## Development

See the `Makefile` for build/test/checkstyle/scan targets, and run `nix develop`
for a shell with the tooling they need.

## Release process

The version in the files `.versync.yaml` lists is always the version of the next
release. On every push, the
[version guard](https://git.myservermanager.com/msm/forgejo-actions-version-guard)
requires it to be the next patch after the last tag, unless the commits since
then call for more: a `feat` needs the next minor version, a breaking change the
next major version. An MR that adds the first `feat` or breaking change since
the last release raises the version itself with `versync bump minor` or
`versync bump major` in `nix develop`.

The `release.yaml` workflow releases `main` through
[auto-release](https://git.myservermanager.com/msm/forgejo-actions-auto-release):

- on the 1st of every month at 04:00 UTC, if the pipeline passed on the latest
  commit of `main`, never a major version
- when run by hand on `main`, majors included. It does not check the pipeline,
  so start it only on a green `main`

It releases only if there are commits since the last tag that would appear in
the changelog. It tags the current commit with the version from the files,
raises them to the next patch in a `release: prepare next cycle` commit and
pushes both. The same run then publishes the tag: the binaries and a Forgejo
release with the changelog from `git-cliff`. Pushing a tag publishes nothing.
Tags carry a `v` prefix, the files do not.
