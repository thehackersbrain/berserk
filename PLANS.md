# berserk CLI: reliability plan

Status: **phases 0 and 1 done on `testing`, 0.6.0rc1 ready to package from `9cb7bb4`; phase 2 done, 0.7.0rc1 ready to package from `4e26404` after 0.6.0; phase 3 done, 0.8.0rc1 ready to package after 0.7.0; phase 4 done on `testing` in `berserk-repo`**. Written 2026-12-27 against v0.5.0 (`743527d`). Tick items off as they land, and add anything learned under "Progress notes" so the next session can pick up from this file alone.

## Goal

Berserk exists to install tools **from their source, at the newest version upstream has**. pacman and the AUR are often some versions behind, which is why there are so many backends. pacman, the AUR and the full system update came later, when berserk became the distro's default package manager, to put everything behind one command. They're no substitute for the catalog.

So a catalog tool should be the latest upstream version, and when berserk says a tool is installed, updated or removed, that's true. Today several backends report success after a failure, some tools can't be removed, and the code that does this work has almost no tests.

**Where a catalog tool comes from**, best first:

1. Nothing to compile (Python, shell, Ruby, JavaScript): upstream's git HEAD, or its PyPI, gem or npm package.
2. Compiled tools (Go, Rust, C): upstream's prebuilt binary from its latest release.
3. No prebuilt binary: compile from upstream (`go`, `cargo`, `custom`).
4. pacman, only while its version is as new as upstream's, or where being slightly behind doesn't matter.

**The catalog is hand-picked.** We maintain `berserk-repo` and write its entries; others can only propose one through a PR. It holds tools that need to be at upstream's latest, not every tool there is, so this plan fixes existing entries and adds no new tools. Entries should stay short and cheap to maintain. Tools that pacman handles well don't get an entry: profiles and categories name them directly (item 24).

**Not goals**: vetting upstreams, script allowlists, checksum gates or extra confirmation prompts for catalog tools. The package crafter does that review when writing the entry. This is a tool manager for a pentesting distro, so dangerous tools are expected and need no warnings.

How sure each finding is: **[ran]** means reproduced locally or checked against the real upstream. Everything else comes from reading the code, so confirm it with a failing test before fixing it.

## Working on this

- Work on the `testing` branch, one phase per session. The approved work is what's written here: if something needs a change to the plan, stop and ask first.
- Clone `berserk-repo` (GitHub, `berserkarch`) next to this repo to try things against the real catalog: `go run . --config ../berserk-repo search nmap`. `check-catalog` goes in `berserk-dev-tools` (GitLab, `berserkarch`), on a `testing` branch.
- `make check` runs vet and the race tests, the same as CI. One test: `go test ./internal/installer -run TestName`.
- Automated tests never touch the network or the real system. CI runs on Ubuntu, so the tests link in a fake os-release (see `cmd/cli_test.go`). What tests replace is a package variable or a struct field (`aur.RPC`, `selfUpdater`, `testingChannel`); follow that pattern.
- Real installs, updates and removals belong in a throwaway Berserk Arch VM.
- Print under `printMu` when code can run in parallel, and run pacman through `runPacman`, which holds a lock.
- Installed systems get everything through `pacman -Syu` and `berserk update`, so check each change against a system that already has the previous version.

## Decisions

- **npm tools go in `~/.local`**, without sudo. Only that user has them, as with pipx, cargo, go and gem tools.
- **npm install scripts are always allowed** for catalog tools.
- **Tools that need root** get `root: true` in the catalog, and berserk links their commands into `/usr/local/bin`, so plain `sudo <tool>` works.
- **`berserk update` also syncs the catalog.** `berserk sync` stays for syncing on its own.
- **Personal settings go in `~/.config/berserk/config.yaml`**, which syncs never touch.
- **Users can choose to compile** with `berserk install --source <tool>`. The default stays upstream's prebuilt binary when there is one.
- **Source first**: never move a catalog tool to pacman just because that's easier.
- **`cargo-update` is a hard dependency** of the berserk package. `berserk doctor` still checks for it and installs it with pacman, only if it's missing.
- **sudo is kept warm by a loop inside berserk**, as yay and paru do.
- **Staying with Go.** A rewrite wouldn't have prevented these bugs.

## New catalog fields

All optional. Older berserk versions ignore unknown **fields**, but an unknown **value** in an existing field (a new `installer` or `runtime`) makes them reject the whole catalog, so every command stops working [ran]. So new behaviour always gets a new field, never a new value.

- `bins: [name, ...]`: the commands the tool provides. Used to check an install, to pick files out of a release archive, to remove go tools, and to make the `root` links.
- `root: true`: make the tool's commands work with plain `sudo`. Validation requires `bins` with it.
- `remove_steps: [...]`: how to remove a `custom` tool. Runs the same way as `steps`.
- `repo` on a custom tool: where berserk looks for a new version. That's the latest release, or the newest version tag if the project makes no releases. With `branch` set too, it follows that branch's commits instead.
- `source:`: a second way to install the tool, by compiling it. Takes the same installer fields as the entry itself (`installer`, `repo`, `package`, `steps`, `depends`), and is validated the same way:

  ```yaml
  - name: ffuf
    installer: binary
    repo: ffuf/ffuf
    asset_pattern: "ffuf_*_linux_amd64.tar.gz"
    source:
      installer: go
      package: github.com/ffuf/ffuf/v2@master
  ```
- `packages: [...]` on a profile or category: pacman packages that belong to it without having a tool entry:

  ```yaml
  profiles:
    - name: recon
      packages: [nmap, masscan]
  ```
- `package` alongside `repo` on a pipx tool: `repo` is still what gets installed; `package` is the name pipx knows it by, used for removal.
- `min_berserk: 0.8.0` in a new `catalog.yaml` at the root of the catalog: the oldest berserk that can use it (item 8).

## Phase 0: tests first

No release of its own; done in the same session as phase 1. Coverage today is 11% in `internal/installer`, with every backend's install, update and remove at 0%, and 0% in `internal/conflict`. The end-to-end tests only install with `--dry-run`.

- [x] **CI on `testing`.** `test.yml` only runs on `main` and pull requests. Add the `testing` branch.
- [x] **Fake system.** Extend the harness in `cmd/cli_test.go` with fake `sudo`, `npm`, `pipx`, `cargo`, `go`, `gem`, `git`, `pacman` and `paru`. Each logs its arguments and can be told to fail, or to copy npm 12's "scripts skipped, exit 0". `PATH` holds only the fakes and links to basic shell tools, so a missing fake fails the test instead of reaching the real system.
- [x] **Fake GitHub.** A local test server for the binary installer. The API address and `/opt/berserk` become replaceable, following the `aur.RPC` pattern.
- [x] **Every backend.** Install, update and remove, each succeeding and failing. Check the commands run, the exit code, the message and the state file.
- [x] **Custom steps** through a real `bash`: variables, `cd`, heredocs, `awk '{print $2}'`, and a `curl | bash` whose download fails.
- [x] **The rest.** Parallel installs under the race detector, `doctor`'s PATH edits in a temp home, and `conflict`'s parsing.
- [x] **`check-catalog`** in `berserk-toolings/berserk-dev-tools`: compares the version each entry would install with the newest one upstream, for every backend and pacman too. It flags entries that are behind, can't be installed, or compile when upstream has a prebuilt binary. It also loads the catalog with berserk itself and runs `bash -n` on custom steps. It learns the new fields as phases 2 and 3 add them. Run by hand before catalog pushes and when reviewing a PR; it can check a single file. It needs the network, so it's not in CI.

### Known failures

`cmd/backends_test.go` and `cmd/custom_test.go` cover what works. These don't yet, all seen on the fake system with today's code. Each gets its test together with its fix.

| What happens | Item |
|---|---|

Rule for every item below: write the test, see it fail, fix it, and commit both together so `main` always passes.

## Phase 1: "installed" must mean installed (0.6.0)

- [x] **1. Shell variables reach the shell** [ran]. `internal/registry/loader.go:110` and `:202` run `os.ExpandEnv` over whole catalog files, so `$dir`, `$$`, `$?` and awk's `$2` are blank before the shell sees them. Expand only `config.yaml` (`:183`), where `$GITHUB_TOKEN` is useful. Catalog steps that use `$USER` or `$HOME` keep working, because the shell expands those itself.
- [x] **2. Steps share one shell** [ran]. `internal/installer/custom.go` runs each step in its own `sh -c`, so variables and `cd` are lost between steps. Run all of them in one `bash`, printing each step's header as it starts and naming the one that failed. An early `exit 0` in a step must not count as the whole install succeeding.
- [x] **3. Failed downloads fail the install** [ran]. `curl … | bash` with a dead URL prints "installed". Use `set -eo pipefail`. This also stops a multi-line step at its first failing line, where today only the last command counts.
- [x] **4. npm install scripts run** [ran]. Arch ships npm 12, which skips unapproved install scripts and still exits 0. Gemini loses two (`@github/keytar`, `node-pty`); Codex has none. Pass `--dangerously-allow-all-scripts`; with it Gemini builds both and starts.
- [x] **5. npm leaves pacman's `/usr` alone.** Install with `--prefix ~/.local` and no sudo.
  - Update only the npm tools in berserk's state. `sudo npm update -g` covers pacman-owned packages too (npm, node-gyp, semver, yarn).
  - Existing systems: for each npm tool in the state that's still in `/usr/lib/node_modules`, install the new copy first, then remove the old one with `sudo npm uninstall -g`.
  - Remove: strip a version suffix like `@latest`, which npm rejects [ran], and look in both places, because the tool may still be in `/usr`.
  - `doctor` checks `~/.local/bin` for npm instead of npm's own prefix.
- [x] **6. Check the result.** If the entry has `bins`, look for them where that installer puts them. If one is missing, the install fails and nothing is recorded.
  - If they're there but the shell wouldn't find them, or would find another copy first, say so. Berserk Arch's zshrc puts `~/go/bin`, `~/.local/bin` and `~/.cargo/bin` at the end of `PATH`, so an older pacman copy in `/usr/bin` wins.
- [x] **7. Readable errors** [ran]. Every failure prints the full usage text after it. Show usage only for wrong flags or arguments.
- [x] **8. The catalog can ask for a newer berserk.** Read `min_berserk` and, when this berserk is older, stop with "update berserk first: sudo pacman -Syu". It has to ship now, so it's already on users' systems when phase 4 needs it. 0.5.0 and older can't know about it.
  - `berserk update` must still do its system steps when the catalog is too new, missing or broken. Today it loads the catalog first and stops there [ran], which would block the very update that fixes it. Only the tools step needs the catalog.
- [x] **8b. berserk doesn't lock the user out of sudo** [ran] (added 2026-12-27). `install` and `update` ran `sudo -v` first, even when nothing needed root. Without a terminal that counts as a failed login, and three in 15 minutes lock sudo for 10. Ask up front only when a tool in the batch needs root, and use `sudo -n` when there's no terminal.

**Done when:** on a VM, Gemini installs and starts, `berserk remove` takes it away (from `~/.local`, and from `/usr` when 0.5.0 installed it), a custom tool with variables across steps works, a dead download URL ends in an error, `berserk update` runs pacman even with a catalog it can't use, and an npm tool installed by 0.5.0 moves to `~/.local` on update.

## Phase 2: update and remove do what they say (0.7.0)

- [x] **9. The state records enough.** Today it holds only the installer, so once a catalog entry changes, nothing knows how to update or remove what was installed. Record the installer, package name, commands with their paths, and version or commit. Entries from older versions get filled in at the next update, which reinstalls those tools once. The items below build on this.
  - pipx: when it already has a package by that name, `pipx install` does nothing and exits 0, yet berserk records the tool as its own [ran]. Say that it was installed by hand, and replace it with the catalog's version (`--force`) or don't record it.
- [x] **10. Remove uses the right name.** `internal/installer/install.go:104` removes by catalog name. Use what the state recorded, then `package`/`bins` from the catalog. A tool that has left the catalog can then still be removed.
  - pipx: eight tools have another package name (certipy, capa, sherlock, pwncat, donut, wifite, responder, bloodhound-python).
  - go: ligolo-ng installs `proxy`.
  - gem and git: `remove` says "removed" for a tool that isn't installed [ran]. Look first, as npm does since item 5.
- [x] **11. Custom tools can be removed** with `remove_steps`. Without them, say what to do by hand, as today.
- [x] **12. `update` only updates** [ran]. `berserk update <tool>` installs a tool you don't have and doesn't record it. Refuse and point to `berserk install`. With `--profile`, skip tools that aren't installed. For pacman tools, "installed" means pacman has it, whoever installed it. Run `pacman -Syu` once, not once per pacman tool.
  - gem: `update` says "updated" for a gem that isn't installed [ran].
  - When the state file can't be read, the full update installs every go tool in the catalog, and tries the same for gem and git tools [ran]. Skip the tools step and report the state file instead.
- [x] **13. The full update covers every backend.** Binary and custom tools are skipped without a word.
  - Binary: download again only when the release tag changes. Read the tag from the `github.com/<repo>/releases/latest` redirect, because the API allows 60 requests an hour without a token and phase 4 brings the catalog to about 33 binary tools. If an install does hit the limit, say so and mention `github_token`.
  - Custom with `repo`: run the steps again when there's a new version, found as described under "New catalog fields".
  - Custom without `repo`: list them, with the command that updates them.
- [x] **14. Python tools from git really update** [ran]. `berserk update` runs `pipx upgrade-all`, which leaves a git tool on its old commit until its version number changes. That affects all 35 pipx tools installed from a repo. Compare the recorded commit with `git ls-remote`, and reinstall with `--force` when it differs.
- [x] **15. `berserk update` syncs the catalog** after pacman and the AUR and before the tools, then reloads it. `--tools` syncs too. If the pull fails, warn and carry on with the catalog that's there.
  - If the pacman step replaced berserk itself, start the new one for the remaining steps. Otherwise the old berserk would read a catalog meant for the new one.
  - Read `~/.config/berserk/config.yaml` on top of `/usr/share/berserk/config.yaml`: a key set in the user's file wins, and `GITHUB_TOKEN` in the environment still wins over both. The catalog's git repo tracks the system file, so a user's edit there blocks the pull once upstream changes it too. Point the README at the user's file, and when a pull fails because the system file was edited, say to move the settings. `cmd/docker.go:42` reads `docker_data_dir` from the system file on its own, so it has to follow the same rule.
- [x] **16. cargo updates work out of the box.** Add `cargo-update` to `depends` in the PKGBUILD. `doctor` installs it with pacman if it's missing, instead of building it with `cargo install`.
- [x] **17. git tools can be retried, and found.** A failed venv setup leaves the clone behind, and the next try says "already cloned". Remove what was created on failure, and create `/opt/berserk` when it's needed instead of relying on `doctor`.
  - Add `/opt/berserk/bin` to `PATH` in `berserk-user-config`'s zshrc, next to the other tool directories. Today only `doctor` adds it.
- [x] **18. No double installs** [ran]. `berserk install netexec nxc` installs the same tool twice. Dedupe after resolving aliases.
- [x] **19. Parallel installs behave.** `install --all` starts 120 installs at once. Run at most 4 at a time. Run custom scripts one by one, because they share the terminal, and npm and gem one at a time each, because each shares one folder.
  - Ask for sudo only when something in the batch needs it.
  - Keep it warm with a loop in berserk that runs `sudo -n -v` every 4 minutes (sudo forgets after 5 by default) until the install or update ends, AUR builds included. It dies with the process, so there's nothing to track or clean up. `-n` means a refresh never prompts mid-install; if one fails, the loop stops and sudo asks as usual.

**Done when:** on a VM, each backend installs, updates and removes a tool cleanly, a git tool picks up a new commit on `berserk update`, a custom tool updates after a new release, and a batch longer than 5 minutes asks for the password once.

## Phase 3: what the new catalog needs (0.8.0)

- [x] **20. Binary installer.** It becomes the main backend, so it has to handle what upstreams really publish.
  - Extract `.tar.xz`, `.tar.bz2`, `.tar.zst` and single-file `.gz` (chisel). Today these are saved as if they were the program.
  - Allow `*` in `asset_pattern`, for names with a version in the middle. Without a `*` it still matches any part of the name, as today.
  - Extract each of `bins`, not just one file (frp has `frpc` and `frps`).
- [x] **21. `root: true` links.** sudo looks in `/usr/local/bin` but not in the home directory, so link the tool's `bins` there.
  - Binary tools are already in `/usr/local/bin` and need no link. For a tool like naabu the setting only matters when it's built with `--source`.
  - Create links on install and on update, so tools that are already installed get them too, and delete them on remove. Only replace or delete files the state says are berserk's.
- [x] **22. A tool can change installer.** Phase 4 moves 24 tools from go or cargo to binary, and `--source` switches back and forth. When the recorded installer differs from the wanted one, install the new way first, then remove the old copy, so it can't hide the new one in `PATH`. If the old copy is a pacman package that others need, leave it.
  - The new command can land on the same path as the old one or its link. Never delete a path the new install now owns.
  - Don't show the "already installed via cargo, use `berserk remove` first" warning for tools berserk itself installed.
- [x] **23. `--source` compiles instead of downloading.** `berserk install --source <tool>` uses the entry's `source:` block and builds upstream's newest commit, which can be ahead of the latest release.
  - The state records the choice. `update` rebuilds only when there's a new commit, and `remove` uses the recorded method.
  - Installing again with or without the flag switches between the two (item 22).
  - Tools that already come from git or get compiled (impacket, hakrawler) install as usual, with a note that there's nothing newer to choose.
  - A named tool that comes from a release and has no `source:` is an error before anything is installed. With `--profile`, `--category` or `--all`, those use the release and are listed.
  - cargo needs `--git` support for this (a `repo` on a cargo tool).
  - `berserk search info` shows whether a tool can be compiled.
- [x] **24. Profiles and categories can list pacman packages** [ran]. Today only tools with a catalog entry can be members, so nmap needs a whole `system` entry just to be in `recon`. A `packages:` list is ignored without a word.
  - When the catalog loads, each listed package becomes a `system` tool with those profiles and categories, so install, search, list, update and remove treat it like any other. The same package in several lists is one tool. One that also has a tool entry is a catalog error.
  - Descriptions come from pacman, so there's nothing to write or keep current.
  - pacman's repos only, not the AUR, which has to ask about each package.
  - A batch installs all its pacman packages in one `pacman -S` call.

**Done when:** on a VM, a tool moves from go to binary, then to `--source` and back, without leaving a copy behind; `sudo responder` runs without a full path; and a profile with a `packages:` list installs them all.

## Phase 4: catalog at upstream's latest (`berserk-repo`)

All found by comparing the entries with their upstreams [ran]. Reaches users only after 0.8.0 is in core, all together, with `min_berserk: 0.8.0`.

- [x] **Stuck on an old major version.** Go puts the major version in the module path, so `@latest` never crosses it: amass gets v4.2.0 from 2023 (upstream is at v5.1.3), dalfox v2.13.2 (v3.3.0), cloudfox v1.17.0 (v2.0.5), and trufflehog a 2022 commit (v3.101.0). All four publish binaries: move them to `binary`.
- [x] **Compiled although a prebuilt binary exists.** 21 of the 24 go tools (the four above included) and 3 of the 4 cargo tools (rustscan, feroxbuster, rusthound-ce) publish Linux binaries. Move them to `binary`: same version or newer, with no compiling. Keep today's go or cargo setup as their `source:` block, pointed at the newest commit; dalfox, cloudfox, amass and trufflehog need theirs worked out for the new major version (trufflehog can't use `go install`). hakrawler, peekr and hiddenwave have none and stay. So does tlsx: its newest release is v1.5.0, but `go install` already gets v1.5.4. ligolo-ng needs the right asset: its proxy and agent are separate downloads. Install each changed entry once: archives name the program inside in different ways, and only an install shows that.
- [x] **frp**: the pattern matches no release asset. Use `frp_*_linux_amd64.tar.gz` and `bins: [frpc, frps]`.
- [x] **sqlmap**: no Python packaging, so pipx can't install it. Use `git` with `entry_scripts: [sqlmap.py]`, which runs upstream's HEAD.
- [x] **linux-exploit-suggester**: a shell script whose latest release has no files to download, and the repo moved to `The-Z-Labs/linux-exploit-suggester`. Use `custom` steps that fetch the script from the `master` branch, with `repo`, `branch: master` and `remove_steps`. Its one release never changes, so following releases would never update it.
- [x] **binwalk**: rewritten in Rust, with no prebuilt binary. Use `cargo`.
- [x] **bulk-extractor**: `bulk_extractor` isn't in the repos, and blackarch's `bulk-extractor` is an old build. Upstream's 2.2.0 comes as source or a `.snap`, so it's part of open question 1.
- [x] **sliver**: its `curl` lacks `-f`, so an error page would be piped into `bash`.
- [x] **bloodhound**: its custom steps only unpack a release binary, so it can be a plain `binary` entry with `bins: [bloodhound-cli]`.
- [x] **Custom tools**: add `repo` so they update (adaptix, which has version tags but no releases, caido-cli, caido-desktop, en-croissant, pe-bear, sliver). claude and opencode install through their own scripts; leave them listed.
- [x] Add `package`, `bins`, `remove_steps` and `root: true` where they're needed. `root` candidates: responder, mitm6, wifite, and naabu for its source build.
- [x] **pacman tools**: replace the `system` entries that are only a name, description and tags with `packages:` lists. Keep an entry where it adds something: an alias (radare2 / `r2`, proxychains-ng / `proxychains4`) or a friendlier name (exiftool / `perl-image-exiftool`).
- [x] **Docs**: `tools.yaml.example` explains the new fields and what we accept in a PR (needs upstream's latest, passes `check-catalog`).
- [x] `check-catalog` passes for every entry, and every listed package exists in pacman's repos.

## Order and publishing

1. Phases 0 and 1 in one session, then phases 2, 3 and 4, each in a fresh session.
2. Each release updates `README.md` (including its `verbose` entry, which doesn't match the code), `CHANGELOG.md` and the berserk page in the wiki, which has a second copy in `official-web/src/content/wiki`. Blog posts stay as they are.
3. **Everything goes through testing first**, never straight to core. That's the workspace's promotion gate (root `TODO.md`, "Testing channel"). One phase is in testing at a time.
   1. The work is done in a VM, on the `testing` branch, and the maintainer commits and pushes it.
   2. On the main machine: pull, review, and merge `testing` into `main`.
   3. Tag a pre-release (`v0.6.0-rc1`). GitHub builds the binary, because the PKGBUILD downloads it from there.
   4. Package it as `0.6.0rc1`, which pacman sorts before `0.6.0` [ran], on `berserk-core-src`'s existing `testing` branch. Push it to `berserkarch-testing` and run `sync-mirror testing`.
   5. On a VM: `berserk testing enable`, then upgrade from stable with `pacman -Syu`, and on a fresh install. Something wrong: fix it and publish rc2. Never reuse a version, because the mirror caches packages.
   6. When the maintainer says it's good: tag `v0.6.0`, put `0.6.0-1` in `berserkarch-testing`, check it on the VM, then run `promote berserk core`, which moves that same signed package to core.
4. **Tooling this needs first**, done on the main machine before the first pre-release. The TODO has it as "App pre-releases", on hold until the next new package, which is this one.
   - `release-app --testing`: tags the pre-release and publishes to `berserkarch-testing`. Today the script only knows `main` and core. It also needs a way to put the final version in testing for `promote`, and the changelog steps that `promote` doesn't do.
   - berserk's `release.yml` has to mark `-rc` tags as pre-releases. Today every tag becomes GitHub's "latest" release, which `berserk self-update` downloads on systems without the package.
   - The PKGBUILD has to turn `0.6.0rc1` into the tag `v0.6.0-rc1`.
5. `cargo-update` and the `PATH` line in `berserk-user-config` go in with 0.7.0. `promote` wants everything on `berserk-core-src`'s `testing` branch promoted together, so both packages move at once.
6. The phase 4 catalog goes on a `testing` branch of `berserk-repo`. On the VM: `sudo git -C /usr/share/berserk checkout testing`; `berserk sync` then follows that branch. It's merged into `main`, which every user syncs, only after 0.8.0 is in core.
7. Commits, pushes and releases happen only when the maintainer says so.

**On installed systems:** everything arrives through `pacman -Syu` and `berserk update`, with no reinstall. Until 0.7.0, the `berserk update` that brings a new berserk still finishes with the old one, so new behaviour starts with the next run. From 0.7.0 on, item 15 takes care of that and catalog changes arrive on their own; before that, only `berserk sync` brings them. Someone still on 0.5.0 who syncs the phase 4 catalog gets "no asset matching" errors until they update berserk.

## Open questions

None. Answered on 2026-12-27:

1. **Which tools that are behind in pacman do we compile?** hcxtools, hcxdumptool and bulk-extractor. yara and radare2 stay on pacman. hydra is at upstream's 9.9 there by now.
2. **Tools that don't work with Arch's Python 3.14** (prowler, pwncat): `python_version` makes pipx download another Python, and `pip_deps` works for pipx tools too. Both are part of 0.8.0.

## Progress notes

- 2026-12-27, before any code change: the packaged 0.5.0 installed `gemini-cli` (0.74.1) and `codex` (0.180.0) into `/usr/lib/node_modules` on the VM. npm 12.2.3 blocked the install scripts of `@github/keytar` and `node-pty`, and berserk still said "gemini-cli installed" and exited 0. `gemini --version` works even so, so starting isn't proof that the scripts ran: check for `node-pty`'s `build/` folder. Both are left installed to test the move to `~/.local` (item 5).
- The fake system is `cmd/testdata/fake.sh` (one script, a symlink per command) and `cmd/fakes_test.go`. Tests steer it with small files in their temp dir, listed at the top of the script. Its exit codes come from the real tools on the VM. Several exit 0 without doing anything, so berserk can't trust the exit code alone: `pipx install` when the tool is already there, `gem uninstall`, `gem update` and `npm uninstall -g` when it isn't. `pipx uninstall` (1) and `cargo uninstall` (101) do fail.
- If the first vim launch on a new install is `git commit -a`, Berserk Arch's vimrc installs its plugins with git's `GIT_INDEX_FILE` still set, which replaces the repo's index with fzf's. The commit is fine; `git reset` repairs the index. The bug is in `berserk-user-config`, not here.
- The fake GitHub is `cmd/github_test.go`. `installer.GitHubAPI` and `installer.GitInstallDir` are linked into the test binary with `-ldflags -X`, so they must stay plain strings, and since every test shares those two, end-to-end tests can't use `t.Parallel`.
- gem tools aren't on `PATH` after an install: `~/.local/share/gem/ruby/<version>/bin` isn't in Berserk Arch's zshrc, only `doctor` adds it. Item 6 can say so, item 17 adds the other missing folder to the zshrc.
- For item 2: en-croissant's first step runs `set -eu`, `cd "$(mktemp -d)"` and `trap 'rm -rf "$(pwd)"' EXIT`. In one shared shell that trap only fires after the last step, in whatever folder the shell is in by then, so berserk can't use an EXIT trap of its own to see whether all steps ran, and a later `cd` in such an entry would delete the wrong folder.
- Under `go test -race` the end-to-end tests build berserk itself with the race detector, so races in its parallel installs fail the test that ran it. The fakes' environment sets `GORACE=atexit_sleep_ms=0`: without it every berserk run takes a second longer.
- `check-catalog` on today's catalog, 120 entries in 36 seconds: 30 to fix, 8 warnings. It finds everything phase 4 lists as behind, compiled or broken, plus three things that aren't there:
  - **prowler** gets 3.11.3, because PyPI's newer versions (5.55.0) don't allow Arch's Python 3.14. With `python_version: "3.12"` or `"3.13"` it would get the latest, if that Python is installed.
  - exiftool (13.68, upstream 13.71) and steghide (0.5.1, 0.5.1.1) are behind in pacman's repos too.
  - name-that-hash moved to `bee-san/Name-That-Hash`; the redirect still works.
- bloodhound, caido-cli, pebear and en-croissant install from the real catalog under `set -eo pipefail`. One limit to know when writing entries: if an install script piped into `bash` exits before curl has sent all of it, curl fails and so does the step. That needs a script bigger than a pipe holds (64 KB); claude's, opencode's and sliver's are 6 to 19 KB.
- How to see whether gemini's install scripts ran: `node -e 'require("node-pty")'` in its `node_modules` folder fails on the copy 0.5.0 installed ("Cannot find module '../build/Debug/pty.node'") and works on one installed with the flag.
- npm tools: `extra/gemini-cli` from pacman installs into the same `/usr/lib/node_modules/@google/gemini-cli` that berserk 0.5.0 used. So before touching anything in `/usr`, berserk asks pacman who owns the folder, and leaves it if that's a package. It also leaves copies that aren't in its state. The move happens on `update` (all, `--tools`, `--backend npm` or by name) and when the tool is installed again.
- `bins` (for phase 4, when the entries get it): a `binary` tool is installed under its catalog name, so that's its only possible entry, and a `git` tool's are its `entry_scripts` without the extension. For `system` and `custom`, berserk looks in all of `PATH`, plus `~/.local/bin`, `~/go/bin` and `~/.cargo/bin` for `custom`. A script that installs into a folder of its own, as opencode's does with `~/.opencode/bin`, would fail the check until a new shell has it in `PATH`: leave `bins` out there, or add a step that links the command.
- The check runs after `install` and `update <tool>`, not in the full update, which goes backend by backend.
- Usage text: a command that rejects its flags or arguments itself returns `usageErrorf(...)` (`cmd/usage.go`); any other error prints without it. A name that isn't in the catalog counts as any other error.
- `min_berserk`: a release candidate counts as its release, so 0.8.0rc1 can use a catalog that asks for 0.8.0, and testers can try both together. Asking for `0.8.0rc2` works too. A value that isn't a version fails every command, like any other mistake in the catalog; `check-catalog` finds it when berserk 0.6.0 or newer is installed. 0.5.0 ignores `catalog.yaml`, checked with the packaged one.
- `berserk update` with a catalog it can't use does the system and the AUR, then ends with an error, because the tools weren't updated. That includes a system where `berserk sync` never ran.
- Phase 1's "Done when" list passed on the VM on 2026-12-27, with 0.6.0rc1 built from `testing`: gemini-cli and codex, installed by the packaged 0.5.0, moved to `~/.local` and start; `remove` took gemini-cli away from `~/.local` and from `/usr`; a custom tool with variables across steps works; a dead URL is an error and isn't recorded; `berserk update` ran pacman (5 packages) with a catalog that asks for 0.8.0. Not run for real: the missing and broken catalogs, which the tests cover, and AUR updates, because there were none.
- When testing on a VM, 0.5.0 without a terminal can lock you out of sudo (item 8b); `faillock --user <name>` shows it. In code, start anything that may be sudo with `installer.Command`, which adds `-n` when there's no terminal. Only the sudo calls inside `custom` steps are out of its reach.
- State entries (item 9) have `installer`, `package`, `bins` (full paths), `version`, `commit` and `updated`. An entry without `updated` comes from 0.6 or older; the full update installs those again once, before the other backends start. `installer.Inspect` finds the details after an install, and `Install` and `Update` return them. A binary's version is its release tag, which can't be looked up afterwards. `system` tools record only the package, and `custom` ones only the `bins` from the catalog, so a custom tool's version is still missing for item 13.
- pipx: a hand-installed package is replaced with the catalog's version, and berserk says so. The way to notice is that no venv from the tool's source is new after `pipx install`. The commit is in the venv's `direct_url.json`; dependencies can have one too.
- pipx and npm both put commands in `~/.local/bin`. npm refuses to overwrite a file it doesn't own, so two tools with the same command name fail there with EEXIST.
- Remove (item 10): a tool berserk recorded that is already gone from disk is dropped from the state with "was already gone", exit 0. One it never recorded and can't find is an error. After an update there are two versions of a gem, and a plain `gem uninstall` then only asks which, removes nothing and exits 0; berserk uses `--all --executables`. Binaries in a root-owned folder are deleted with sudo; before, that failed.
- `remove_steps` (item 11) are allowed with any installer, so an entry that moves from `custom` to `binary` can keep them for tools installed before (item 22). They run also when only leftovers are there, so write them to cope with missing files (`rm -f`). Give custom entries `bins` too: without them berserk can't tell that a tool was deleted by hand, and keeps listing it.
- Update (item 12): a tool that's recorded but was deleted by hand is brought back, as it always was for most backends; `gem update` needed help with that. Named pacman tools are covered by one plain `pacman -Syu`, which runs before the other tools and no longer reinstalls the named packages.
- A tool whose catalog entry moved to another installer is skipped by the full update until item 22 handles it.
- New versions (item 13): a version tag counts only when it's plain numbers (`v1.2`, `1.2.3`), so release candidates and nightlies don't. A project with other tags and no releases needs `branch` in its entry. `update --backend` takes `binary` and `custom` too. A recorded command that was deleted also makes the full update install the tool again. The full update names tools that left the catalog.
- GitHub answers 401 for a missing repo over git, so `git ls-remote` asks for a login; berserk turns that off with `GIT_TERMINAL_PROMPT=0`.
- pipx (item 14): tools from git are left out of `upgrade-all` with `--skip` and reinstalled when the repo's HEAD moved. The reinstalls run after `upgrade-all`, not alongside, because it reads every venv, skipped ones too.
- Sync (item 15): berserk compares the catalog's commit with GitHub's first, so sudo is needed only when there's something new. git refuses to read root's repo as a user unless it gets `-c safe.directory=...`. The new berserk is started with plain `update --tools`, so later versions have to keep understanding that. The user's config applies only to `/usr/share/berserk`, not to a directory given with `--config`. An `install_dir` that doesn't exist yet is created; before, that failed.
- cargo (item 16): **the PKGBUILD's `cargo-update` dependency is still to do on the main machine.** Until then the full update works without it: berserk updates its own cargo tools with `cargo install <crate>`, which rebuilds only when there's a newer version.
- git (item 17): **`/opt/berserk/bin` in `berserk-user-config`'s zshrc is still to do on the main machine.** `berserk install` finishes a clone that an older berserk left half done, and refuses to touch a folder there that isn't a clone of the tool's repo.
- Batches (item 19): the limit of 4 covers the full update as well, where all backends used to start at once. The full update asks for the password before `pacman -Syu`, so the same loop keeps it for the tools. `parallel: false` still only applies to installs and named updates; the full update's backends run side by side either way.
- Phase 2's "Done when" list passed on the VM on 2026-12-27 with 0.7.0rc1: all nine backends installed, updated and removed a real tool; a clone set back one commit, a pipx tool with an older recorded commit, and a binary and a custom tool with an older recorded version were all brought up to date by one `berserk update`; and after a 335-second step sudo still worked without asking, while a control without berserk had forgotten the password. Older versions were simulated in the state file, not waited for. AUR updates and a real berserk upgrade in the middle of an update ran only on the fake system.
- Binary (item 20): `bins` now decides which files are taken from an archive and what they are called; without it, one named like the tool. This replaces the earlier note that a `binary` tool can only be installed under its catalog name. An `asset_pattern` with a `*` has to match the whole name. `.deb`, `.rpm`, `.apk` and other packages are never picked. In an archive an executable wins over a completion script of the same name. The new programs are unpacked first and then moved into place, so a bad release leaves the old ones working.
- For phase 4, these installed and ran for real: `chisel_*_linux_amd64.gz`, `frp_*_linux_amd64.tar.gz` (frpc, frps), `ligolo-ng_proxy_*_linux_amd64.tar.gz` (proxy), `x86_64-linux-rustscan.tar.gz`, `gospider_*_linux_x86_64.zip`, `dalfox-*-linux-x86_64-musl.tar.gz`, `cloudfox-linux-amd64.zip`, `amass_linux_amd64.tar.gz`, `bloodhound-cli-linux-amd64.tar.gz` (bloodhound-cli), `rusthound-ce-Linux-gnu-x86_64.tar.gz`, `kerbrute_linux_amd64`, `pretender_Linux_x86_64.tar.gz`, `waybackurls-linux-amd64`, `x86_64-linux-feroxbuster.tar.gz`, `naabu_*_linux_amd64.zip`.
- Links for sudo (item 21): recorded as `links` in the state. A link is only replaced or deleted if the state has it and it still points where berserk put it. Tools whose commands sudo finds anyway (`binary`, `system`) get none. If something else is in the way, the tool is installed and recorded, but the command ends with an error that says so. The full update makes and removes links too, also for tools with nothing new.
- Changing installer (item 22): happens on `install`, `update <tool>` and the full update. The old copy waits as `.NAME.berserk-old` next to its place while the new one is installed, because npm refuses to overwrite a command that is not its own and pipx silently leaves it. If the new install fails, the old copy goes back. Checked for real: cowsay between pipx and npm (both write `~/.local/bin/cowsay`) and hexyl between cargo and a release.
- For phase 4: an entry that moves away from `custom` should keep its `remove_steps`, or gain them. Without them berserk can only name the files to delete by hand. bloodhound needs none, because the new command lands on the path of the old one.
- A `binary` entry that drops a name from `bins` also has that command deleted at the next update.
- Compiling (item 23): `source: true` in the state marks tools the user chose to compile. berserk asks git for the newest commit and builds exactly that one (`go install path@<commit>`, `cargo install --git … --rev <commit>`), because the Go proxy can serve an old `@master`. A `@branch` in the go package, or `branch`, picks the branch; without either it is the default one. `update` leaves a compiled tool alone until there is a new commit, also when it is named.
- A cargo tool with a `repo` always installs from its commits, also outside a `source` block. No entry has that today. A `source` block needs an installer that builds (go, cargo, git, pipx or custom) and a repo berserk can ask. `bins`, `root` and `remove_steps` come from the entry unless the block has its own.
- Installing again without `--source` goes back to the release, also through `--profile` and `--all`. If an entry loses its `source` block, the next update moves the tool to the release.
- Checked for real: ffuf 2.3.0 from its release, to `master` at 8d65e03 with `--source`, and back, with one copy each time.
- Package lists (item 24): each listed package becomes a `system` tool when the catalog loads. A package whose name is also a tool, an alias or an `arch_package` is a catalog error, which names the lists and the entry. Any `system` tool without a `description` now gets pacman's in `list`, `search` and `search info`, so phase 4 can leave them out of entries as well.
- All pacman packages of a batch go in one `pacman -S`, before the other tools. Names pacman does not know are reported and left out, because pacman would install nothing at all. If pacman itself fails, berserk does not try again one by one: that would ask the same question many times. Tools with `depends`, and tools that move to pacman from another installer, still go on their own.
- `check-catalog` follows the same rules as berserk for release files, now with `*`, and checks the packages in `packages:` lists. It does not look at `source` blocks beyond loading them.
- Phase 3 "Done when" ran for real with 0.8.0rc1: waybackurls went from go to its release, to `--source` and back, with one copy each time and `sudo` finding it throughout; `sudo responder --version` ran without a path, installed with pipx and also as a git tool; and a profile with `packages: [nmap, masscan]` installed both with one pacman call. Everything was removed again. It also showed that a git tool that ran with sudo couldn't be removed, because root owns its Python caches. That's fixed.
- responder for phase 4: the current entry (pipx, `lgandx/Responder`) only needs `bins: [responder]` and `root: true`. With those, `sudo responder` ran for real.
- pipx tools that run with sudo can leave root's caches in their venv too. pipx compiles most files when it installs, so this wasn't seen, but `pipx uninstall` would fail on one.
- Phase 4 ran every entry of the catalog that isn't from pacman, not only the changed ones, and started its commands. Being installed says little: these installed fine and crashed at startup. evil-winrm and wpscan (Arch has Ruby's standard library in separate packages: `ruby-stdlib`), krbrelayx's addspn and dnstool (`ldap3-ad-auth`), routersploit (missing Python packages; now a `git` tool, so its command is `rsf`), prowler and pwncat (Python 3.14). `check-catalog` can't see this, because it installs nothing.
- donut wasn't in the plan: pipx refuses a Python package without a command. It's compiled with upstream's Makefile now.
- adaptix: `mingw-w64` is a pacman group, so pacman asked which members to install. It's `mingw-w64-gcc` now. Its old steps deleted `/opt/adaptixc2` first, and with `repo` they would have run at every new version and taken the user's profile, certificate and data along. An update now builds in `/var/tmp` and keeps those.
- `/tmp` is in memory on Arch, so big builds belong in `/var/tmp`.
- en-croissant's icon was missing because the one it unpacked is a link to a file it didn't unpack.
- pebear is the only entry whose steps still use GitHub's API, which allows 60 requests an hour without a token: its file name has the Qt version in it.
- Checked for real with 0.8.0rc1: all `source:` blocks compile and run; adaptix was updated over an edited profile and its server started; and bloodhound, caido-cli, routersploit, name-that-hash and mitm6, installed with the old catalog, moved to the new one with one `berserk update --tools`.
- `pipx install --force` ignores `--python` and exits 0, so berserk moves the venv out of the way to change a tool's Python, and puts it back if the install fails. pipx's metadata has the Python of each venv, so nothing new is recorded in the state. A changed `pip_deps` alone isn't noticed until the tool is installed again.
- Sources compared on 2026-12-27, for every `binary` entry: no release is older than what `go install` or crates.io gives. tlsx is the exception, and stays on `go`. Most repos have commits after their release, which `--source` gets. berserk notices a new release by its tag, so files that upstream replaces under the same tag aren't noticed.
- bulk-extractor: upstream's `.snap` runs on Arch when unpacked, but was built without E01 support. Compiled, it links to `re2` and `abseil-cpp`, which get a new library version in Arch about every three months, so the entry installs copies of both next to it.
- Other compiled tools link to Arch's libraries too (hcxtools to OpenSSL and curl). Those rarely change version, but when they do, the tool stops working until it's installed again: `berserk update` doesn't look for that.
