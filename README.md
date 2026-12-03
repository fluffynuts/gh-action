# gh-action

Manage the versions of GitHub Actions in a repository: see what versions an action has, and bring every action your workflows use up to date.

## Install

Linux and macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/fluffynuts/gh-action/master/install.sh | sh
```

Windows (PowerShell):

```powershell
irm https://raw.githubusercontent.com/fluffynuts/gh-action/master/install.ps1 | iex
```

Either downloads the latest release for your machine, checks it against the release's `SHA256SUMS`, and runs `gh-action --install`, which puts the binary in `~/.local/bin`. If that folder isn't on your `PATH`, you're told; on Windows it is added to your user `PATH` (open a new terminal to see it).

Once installed, `gh-action --upgrade` does the same job to update itself.

You can also download a zip from the [releases page](https://github.com/fluffynuts/gh-action/releases), unzip it, and run `gh-action --install` from the folder it makes.

## Use

### `gh-action show <action>`

Prints the action's description and its latest ten versions, newest first:

```
$ gh-action show checkout
actions/checkout - Checkout a Git repository at a particular version
  v5.0.0
  v4.3.0
  ...
```

`checkout` means the official `actions/checkout`; anything with an owner (`someone/their-action`) is looked up exactly as written, so third-party actions work too. Moving tags like `v4` are left out when a more specific `v4.x.y` exists. Prereleases are not listed.

### `gh-action upgrade [-f] [path]`

Finds every `uses: owner/action@version` in the repository's workflows (`.github/workflows/*.yml|yaml`) and composite actions (`.github/actions/**/action.yml|yaml`), and offers the ones with newer versions, all pre-checked:

```
The following actions have available upgrades:
❯ [x] actions/checkout  v3 → v4 (major)
  [x] actions/setup-go  v5 → v6 (major)
(↑/↓ to move, space to toggle, enter to upgrade the checked ones, q to quit)
```

Press enter to upgrade everything, or space on an item to leave it out. When there's no terminal (a pipe, CI) it lists the upgrades and asks `Upgrade all? [Y/n]`. Files are edited in place, only on the lines that change, and nothing is committed.

- `-f`, `--force`: upgrade everything without asking, for cron jobs and CI.
- `path`: the repository to work on. Without it, the closest `.github` folder at or above the current folder is used, so it works from any subfolder of a repository.

Your pinning style is kept: `v3` moves to `v4`, `v3.1.0` to `v4.2.1`, and a commit SHA pinned with a version comment (`uses: actions/checkout@<sha> # v3.1.0`) moves to the new commit and the comment is updated. A SHA pin whose tag has since moved to a newer commit (`# v4`, with `v4` re-pointed) is offered as a new commit of the same version (`v4 → v4 (new commit)`) when no newer version exists; `status` shows it as `v4 (new commit)` and `verify` counts it as an upgrade. Refs that aren't versions (`@main`), SHA pins without a version comment, local actions (`./...`), `docker://` actions and unreachable repositories are skipped, and said so.

The exit code is non-zero if any lookup or write failed; the upgrades that could be made still are. With nothing to upgrade it prints `Nothing to do`.

### `gh-action status [path]` and `gh-action verify [path]`

Lists the actions each workflow file uses, with the latest version in brackets when there is an upgrade:

```
release.yml
  - actions/checkout    v3 (v4)
  - actions/setup-node  v4.0.2
test.yml
  - actions/checkout    v4
```

On a terminal, a current version with no upgrade is green; one with an upgrade is red, with the latest version in green (set `NO_COLOR` to turn colour off). `path` works as it does for `upgrade`.

`status` exits 0 whenever it produces output, including when upgrades are available, and 1 for a real error (no `.github` folder found, a file that can't be read). `verify` is the same but exits 2 when any upgrade is available, so it can fail a CI job; it exits 1 if an action couldn't be checked and there were no upgrades to report.

### GitHub API access

Versions come from GitHub's API, which limits anonymous callers to 60 requests an hour. gh-action uses a token from `GITHUB_TOKEN`, `GH_TOKEN`, or `gh auth token` when it can find one.

## Build

```sh
./make.sh          # or: make, or ./make.ps1 on Windows
./make.sh test
./make.sh dist     # a release zip in dist/ for GOOS/GOARCH
```

`VERSION` holds `major.minor`; CI adds its run number as the patch. `gh-action --version` prints the version, the commit and when it was built.

Every push runs the tests on Linux, macOS and Windows and builds a zip for each platform. A push to `master` (a merge, or a direct push) also publishes a GitHub release, whose notes are the merged pull request's title and description, or the commit message for a direct push.

## Licence

BSD 2-Clause: see [LICENSE](LICENSE).
