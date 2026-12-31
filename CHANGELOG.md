# Changelog

**Repository:** [berserk](git@github.com:thehackersbrain/berserk.git)
**Generated:** 2026-12-19 23:46:44
**Path:** `/home/musashi/projects/berserkarch/berserk-apps/berserk`

## v0.9.0

AppImages from GitHub releases get a menu entry, and tools can start with variables from the catalog, both without install steps.

### ✨ Features

- `binary` tools can be AppImages: `asset_pattern: "*.AppImage"`. berserk installs the menu entry and icons that come inside, keeps them up to date, and removes them with the tool. New releases are found as for any other `binary` tool.
- `env` in an entry sets variables that a `binary` tool always starts with, and `vm_env` those it needs only in a virtual machine. They work from the menu too, and one you set yourself wins. When an entry's variables change, the next update applies them without a new download.
- AppImages that berserk 0.8 installed get their menu entry at the next update, without a new download.

### 🐛 Fixes

- Downloads from GitHub have no time limit any more. They used to be cut off after 5 minutes, which is too short for a 200 MB AppImage on a slow connection. A download now fails when nothing arrives for a minute.

## v0.8.0

Tools can come from any release, or be compiled from the newest commit, and switch between the two.

### ✨ Features

- `berserk install --source <tool>` compiles upstream's newest commit instead of downloading a release, for tools whose catalog entry has a `source` block. Updates then follow the commits. Installing without `--source` goes back to the release. `berserk search info` shows which tools can do this.
- `binary` tools can come as `.tar.xz`, `.tar.bz2`, `.tar.zst`, plain `.tar`, or a single compressed program. `asset_pattern` can have a `*` for the version in a name, and `bins` lists the programs to take from an archive.
- `root: true` in an entry makes its commands work with plain `sudo`, through links in `/usr/local/bin`.
- When a catalog entry changes its installer, the next update installs the tool the new way and removes the old copy. It used to skip the tool.
- Profiles and categories can list pacman packages in `packages:`, without a tool entry for each.
- Several pacman packages in one install share one `pacman -S`, and one question.
- `cargo` tools with a `repo` are built from git.
- `system` tools without a description show pacman's.
- `python_version` works for a Python that isn't installed: pipx downloads it. When an entry's `python_version` changes, the next update installs the tool again with that Python.
- `pip_deps` works for `pipx` tools too.

### 🐛 Bug Fixes

- Release files in a format berserk couldn't unpack were saved as if they were the program, and counted as installed.
- `binary` never picks a `.deb`, `.rpm` or another package.
- `berserk install` no longer tells you to remove a tool first when berserk itself installed it.
- `berserk remove` works for git tools that ran with `sudo` and left files of root's behind.

## v0.7.0

`berserk update` and `berserk remove` now do what they say, for every kind of tool.

### 💥 Breaking Changes

- `berserk update <tool>` only updates. For a tool that isn't installed it fails and points to `berserk install`; it used to install it without recording it. `--profile` skips tools that aren't installed.
- `berserk update` also updates the tools catalog, as `berserk sync` does. A directory given with `--config` is left alone.
- Your settings belong in `~/.config/berserk/config.yaml`. Keys set there win over `/usr/share/berserk/config.yaml`, which still works, but an edit there can block catalog updates.

### ✨ Features

- The full update covers `binary` tools, when there's a new release, and `custom` tools whose catalog entry names a `repo`. Custom tools without one are listed, with the command that updates them. `--backend` takes `binary` and `custom` too.
- Custom tools can be removed: a catalog entry can say how in `remove_steps`. Without them, berserk names the files to delete by hand.
- berserk records what it installed: the package's own name, its commands, and the version or commit. Tools installed by older versions are updated once on their own, at the next `berserk update`, to fill that in.
- If a system update brings a new berserk, that one does the rest of the update.

### 🐛 Bug Fixes

- Python tools installed from a git repo are updated when the repo has new commits. `pipx upgrade-all` left them alone until their version number changed.
- `berserk remove` works for tools whose package or command has another name, such as certipy and ligolo-ng, and for tools that have left the catalog. It removes all versions of a gem, uses `sudo` for binaries in `/usr/local/bin`, and no longer says "removed" when there was nothing to remove.
- `berserk install` replaces a pipx package you installed by hand with the catalog's version, and says so. It used to keep the old one and record it as its own.
- A git tool whose setup failed can be installed again, and `/opt/berserk` is created when it's needed.
- The full update no longer fails when `cargo-update` is missing. `berserk doctor` installs it with pacman instead of compiling it.
- At most four tools are installed at a time; `install --all` used to start them all at once. Custom scripts, npm tools and gems run one by one.
- A long batch asks for the sudo password once.
- A tool named twice, or by its name and an alias, is installed once.
- Several pacman tools named in one `berserk update` share a single system update.
- With an unreadable state file, `berserk update` skips the tools and says why, instead of installing every go tool in the catalog.
- An `install_dir` that doesn't exist yet is created.
- When GitHub's request limit is used up, the error says so, and how to raise it.

## v0.6.0

"Installed" now means the tool really is installed.

### 💥 Breaking Changes

- npm tools go in `~/.local` instead of `/usr`, and need no `sudo`. Copies that older versions put in `/usr` move over at the next `berserk update`: the new copy is installed first, then the old one is removed. Copies that belong to a pacman package, such as `extra/gemini-cli`, are left alone.
- `berserk update` updates only the npm tools berserk installed. It used to run `sudo npm update -g`, which also changed pacman's own npm packages.
- The steps of a `custom` tool run in one bash, with `set -eo pipefail`. Variables and `cd` carry over from step to step. A step fails at its first failing command, also inside a pipe, unless it handles the failure itself.

### ✨ Features

- Catalog entries can list the commands they install in `bins`. If one is missing after the install, the install fails and isn't recorded. If your shell wouldn't find a command, or would run another copy first, berserk says so.
- A catalog can ask for a newer berserk, with `min_berserk` in `catalog.yaml`. An older berserk then says to update it first, instead of failing on entries it doesn't understand.

### 🐛 Bug Fixes

- The install scripts of npm tools run. npm 12 skips them and only warns, so `gemini-cli` was reported as installed with parts of it missing.
- `berserk remove` works for npm tools.
- A failed download piped into a shell (`curl ... | bash`) no longer counts as installed.
- Shell variables in `custom` steps reach the shell. berserk used to replace `$dir`, `$?` or awk's `$2` with nothing. Only `config.yaml` is still expanded.
- `berserk update` still updates the system and the AUR when the catalog is missing, broken or too new, then reports that the tools weren't updated. `berserk self-update` no longer needs the catalog either.
- berserk asks for the sudo password up front only when something it's about to do needs root. Without a terminal (scripts, cron), it no longer tries to ask: each try counted as a failed login, and three locked you out of sudo for ten minutes.
- The usage text is shown only for wrong flags or arguments, not after every error.
- `berserk doctor` checks `~/.local/bin` for npm, where berserk's npm tools are.

### 🔧 Internal

- End-to-end tests install, update and remove with every backend against stand-ins for the system's commands and GitHub. CI also runs on `testing`.

## v0.5.0

### ✨ Features

- `berserk testing enable` and `berserk testing disable` turn the opt-in `berserkarch-testing` repo on and off; `berserk testing` shows which it is. It needs `berserk-mirrorlist` 0.4.0. Enabling checks that pacman really puts the repo above `berserkarch-core`, and undoes itself if not.

## v0.4.1

### 🔧 Internal

- The help text and package description now say what berserk is: the default package manager for Berserk Arch, for system packages, the AUR and security tools.

## v0.4.0

### 💥 Breaking Changes

- `berserk update` without arguments now updates the whole system: news, `sudo pacman -Syu`, AUR packages, then the tools berserk installed. `berserk update --tools` does what it did before.

### ✨ Features

- `berserk install` looks for names that aren't in the catalog in pacman's repos, then in the AUR. Every name is checked before anything is installed.
- AUR packages are built by `paru`, as your user and never as root. berserk shows who maintains the package and always asks first, even with `--yes`; without a terminal it refuses. `--no-aur` leaves the AUR out.
- Before a full update, berserk shows Arch Linux and Berserk Arch news since the last one. A feed that can't be read doesn't hold the update back.
- New at login (from the berserk package): unedited copies of the qt5ct and qt6ct configs follow the system's new defaults. Edited files are never touched.

## v0.3.0

### 💥 Breaking Changes

- berserk runs only on Arch Linux and Arch-based distros. On anything else every command except `--help` and `--version` stops with an error that names the detected system. v0.2.7 is the last release that ran on Kali, Parrot and Debian.
- The apt code is gone. The catalog fields `debian_package` and `depends.debian` are ignored, so catalogs that still have them load as before.

### ✨ Features

- `berserk self-update` no longer overwrites a binary that a pacman package owns. It downloads nothing and offers to run `sudo pacman -Syu` instead. It always asks first, even with `--yes`, and only prints the command when there's no terminal. Binaries pacman doesn't own (`make install`, `go install`) still get the latest GitHub release. Symlinks are resolved before the check, and if the check itself fails, nothing is replaced.

### 🔧 Internal

- Arch-based distros are recognised by `ID`, `ID_LIKE` or `/etc/arch-release`, so derivatives without `ID_LIKE=arch` work too.

## v0.2.7

### ✨ Features

- `berserk fix` takes over btweak's `fix` (btweak is retired; the berserk package replaces `berserk-btweak`):
  - `--db-lck` removes a stale `/var/lib/pacman/db.lck`, and refuses while pacman is running.
  - `--keyring` (`-g`/`--gpg`, btweak's name) runs `pacman-key --init` and `--populate`, makes sure the Berserk Arch package key (`E5B40954…469A`) is trusted (fetched by its pinned fingerprint from keyserver.ubuntu.com only if missing), then updates `archlinux-keyring` and `berserk-keyring`. btweak instead trusted the maintainer's git commit key, which signs no packages.
  - `-n`/`--dry-run` prints the commands; `-y` passes `--noconfirm` to pacman.
- `berserk doctor` also reports a stale pacman lock, a missing or untrusted Berserk Arch key, and a signing subkey that has expired or expires within 30 days.

## v0.2.6

### ✨ Features

- `berserk list -c` shows a CONTAINERS column next to TOOLS, so categories used only by containers no longer look empty.

### 🐛 Bug Fixes

- `install --category` matches names case-insensitively and trims spaces, so `-c "Web, recon"` installs both. Unknown categories are an error instead of being skipped, and a category used only by containers says so.
- `list -d` no longer needs the tool registry to load; a broken `packages/*.yaml` doesn't hide the container catalog.
- A container with a category missing from `categories.yaml` is now a warning in `run`, `search` and `list -d`, instead of hiding the whole catalog (`search`) or aborting (`list -d`).
- `search --category` matches container categories exactly (case-insensitive), like tools: `-c web` no longer returns `webapp` containers.
- `berserk run` prefers a case-insensitive exact name match, so `run chrome` picks `Chrome` instead of reporting it as ambiguous with `Chromium`.
- Container catalogs in the pre-0.2.0 group format are rejected with a hint to run `berserk sync`, instead of loading as empty containers. Duplicate and nameless container entries are rejected too.

### 📝 Documentation

- README covers `install --category` and the flat container format; `search --help` and `list -d` help no longer describe container groups.

## By Tags

### 🚀 Major Changes

- **Added things in .gitignore** ([3387eb6](git@github.com:thehackersbrain/berserk/commit/3387eb607a6b4bae0873d6a81b3c142eea2e7c1d)) - *Gaurav Raj* `2026-05-11 02:50`
- **Fixed some errors** ([e475590](git@github.com:thehackersbrain/berserk/commit/e4755907f0bbf31e2fd3c9ef4cbefa1a223d076c)) - *Gaurav Raj* `2026-05-10 15:31`
- **Added some files** ([e2002df](git@github.com:thehackersbrain/berserk/commit/e2002dfee31ae374abaa58aa4f157f2bf9793973)) - *Gaurav Raj* `2026-05-10 10:35`
- **Splitted tools repo from package** ([07894e3](git@github.com:thehackersbrain/berserk/commit/07894e3ec05cdaa49d650dd28c98b6ebb550534c)) - *Gaurav Raj* `2026-05-10 06:08`

### ✨ Features

- **Added option to install tools via category** ([426bfda](git@github.com:thehackersbrain/berserk/commit/426bfdae2831ceb03d4faf8e3a74cd6818c4c2b0)) - *Gaurav Raj* `2026-05-13 14:20`
- **Added new todos** ([77ce150](git@github.com:thehackersbrain/berserk/commit/77ce1505190cda1f3e89613a479afab47fc1267f)) - *Gaurav Raj* `2026-05-13 12:52`
- **Added new todos** ([2a2d48c](git@github.com:thehackersbrain/berserk/commit/2a2d48c60a93958c379677f995aece15c174246f)) - *Gaurav Raj* `2026-05-13 12:51`
- **Added new todos** ([7402136](git@github.com:thehackersbrain/berserk/commit/74021367fb06e47b6e4ef505f7d6e2589f5cc751)) - *Gaurav Raj* `2026-05-13 04:31`
- **Added new todos** ([abedb7c](git@github.com:thehackersbrain/berserk/commit/abedb7ce5eafbd0dce7713e44cce4016a7bed762)) - *Gaurav Raj* `2026-05-13 04:30`
- **Added docker containers x2** ([619f67d](git@github.com:thehackersbrain/berserk/commit/619f67d46e7fdb7d5037722dea3bb8562e8c79bc)) - *Gaurav Raj* `2026-05-11 06:27`
- **Added things in .gitignore** ([809061c](git@github.com:thehackersbrain/berserk/commit/809061cc6b2adebc524447ec163ecd95b4883ff3)) - *Gaurav Raj* `2026-05-11 01:56`
- **Added some things** ([71a6430](git@github.com:thehackersbrain/berserk/commit/71a64307d42b2b89b3fb8bad435c8d68d7724c84)) - *Gaurav Raj* `2026-05-11 01:15`
- **Added deps for kali** ([06f8114](git@github.com:thehackersbrain/berserk/commit/06f81145a4f5cc9c557b5657df37dfcd3aae9a2c)) - *Gaurav Raj* `2026-05-10 14:06`
- **Added option to update tools based on backends** ([22c90fb](git@github.com:thehackersbrain/berserk/commit/22c90fb09890e818246b66c8188d980a2b372fb2)) - *Gaurav Raj* `2026-05-10 13:47`
- **Added some files** ([ea064b8](git@github.com:thehackersbrain/berserk/commit/ea064b81a47981a790effe1faf787b71c42c672c)) - *Gaurav Raj* `2026-05-10 11:07`
- **Added checks for doctor subcommand** ([78299f4](git@github.com:thehackersbrain/berserk/commit/78299f4fa2033c9db4e0fcf672210fa98d5d68bb)) - *Gaurav Raj* `2026-05-10 09:48`
- **Added sync command** ([d87dcba](git@github.com:thehackersbrain/berserk/commit/d87dcba7a63354b58c68291189cfa6baa0519dfb)) - *Gaurav Raj* `2026-05-10 06:25`

### 🐛 Bug Fixes

- **Fixed bugs** ([b76d4f0](git@github.com:thehackersbrain/berserk/commit/b76d4f07dbee7d90f68ed7d3796cd80329487cdf)) - *Gaurav Raj* `2026-05-11 23:37`
- **Fixed search not working x5** ([9d1f61f](git@github.com:thehackersbrain/berserk/commit/9d1f61f9af4555a64368147905706246652a96f8)) - *Gaurav Raj* `2026-05-11 07:33`
- **Fixed search not working x4** ([9fc5d7b](git@github.com:thehackersbrain/berserk/commit/9fc5d7b4362023ebd26107453b810c3315fa7e12)) - *Gaurav Raj* `2026-05-11 07:13`
- **Fixed search not working x4** ([13a5219](git@github.com:thehackersbrain/berserk/commit/13a521994b2d5c348741d19a2687764e2fbd60e9)) - *Gaurav Raj* `2026-05-11 07:01`
- **Fixed search not working x3** ([ecb2020](git@github.com:thehackersbrain/berserk/commit/ecb202079a6d600a30b7d5b8acffb6bc3895292a)) - *Gaurav Raj* `2026-05-11 06:53`
- **Fixed search not working x2** ([3b5f73e](git@github.com:thehackersbrain/berserk/commit/3b5f73eb392ce1df80c94f1a8b7ca9ac7372949f)) - *Gaurav Raj* `2026-05-11 06:43`
- **Fixed search not working** ([1f23edf](git@github.com:thehackersbrain/berserk/commit/1f23edf456af41a18ac3398a4be063a40e77c5e9)) - *Gaurav Raj* `2026-05-11 06:35`
- **Fixed various bugs** ([cfa8e56](git@github.com:thehackersbrain/berserk/commit/cfa8e5697b8e370c66823f54325e40f69677a543)) - *Gaurav Raj* `2026-05-11 01:49`
- **Fixed some errors x3** ([2989f77](git@github.com:thehackersbrain/berserk/commit/2989f77382310acac875e9838987c4e9b05c176c)) - *Gaurav Raj* `2026-05-10 16:01`
- **Fixed some errors x2** ([688c44e](git@github.com:thehackersbrain/berserk/commit/688c44eb85f6faf82caf3e4356b511db83348f14)) - *Gaurav Raj* `2026-05-10 15:48`
- **Fixed self-update thing** ([6f837d3](git@github.com:thehackersbrain/berserk/commit/6f837d311a133bb0ac541f73c56a307d7f8a2ff8)) - *Gaurav Raj* `2026-05-10 10:00`
- **Fixed working with sudo** ([cfcb7e4](git@github.com:thehackersbrain/berserk/commit/cfcb7e4983c4ff9fbd8e0ff7b36d9852b7830ecd)) - *Gaurav Raj* `2026-05-10 07:49`

### 📖 Documentation

- **Updated README** ([1d43e1f](git@github.com:thehackersbrain/berserk/commit/1d43e1f31e519448287ba81e36ba75bcf5e0a0c8)) - *Gaurav Raj* `2026-05-10 16:38`
- **Updated README** ([92874d7](git@github.com:thehackersbrain/berserk/commit/92874d75a6f518b0ff5069650a94d12d06e46996)) - *Gaurav Raj* `2026-05-10 11:39`
- **Updated README** ([0c4323f](git@github.com:thehackersbrain/berserk/commit/0c4323f4a451d63af1b7357056d6bcb2f4e5a26c)) - *Gaurav Raj* `2026-05-10 11:11`
- **Updated docs** ([e1456a9](git@github.com:thehackersbrain/berserk/commit/e1456a9a6323dc59d3530b32dc173340304da34a)) - *Gaurav Raj* `2026-05-10 10:11`

### 👷 CI/CD

- **Updated workflow** ([dc09085](git@github.com:thehackersbrain/berserk/commit/dc090856051938dd8a5c2298484f89efc0290eff)) - *Gaurav Raj* `2026-05-10 10:27`
- **Updated workflows** ([73cb57d](git@github.com:thehackersbrain/berserk/commit/73cb57d6d7dc919098707971ad8d829d3390af92)) - *Gaurav Raj* `2026-05-10 10:21`

### 📦 Dependencies

- **Updated version info** ([3fc14a0](git@github.com:thehackersbrain/berserk/commit/3fc14a0f5de2f964a6465363275c277ac472eccb)) - *Gaurav Raj* `2026-05-13 14:25`
- **Updated things** ([7f527f2](git@github.com:thehackersbrain/berserk/commit/7f527f23ff8557a36a17885e7f356628fe65c250)) - *Gaurav Raj* `2026-05-12 00:36`
- **Bumped version info** ([774129d](git@github.com:thehackersbrain/berserk/commit/774129de8d0cfd1480192c1a3a39ea1ddc11f20a)) - *Gaurav Raj* `2026-05-10 16:08`
- **Updated doctor checks** ([2385187](git@github.com:thehackersbrain/berserk/commit/2385187f86d89e29c002b51fa90c09fce197950b)) - *Gaurav Raj* `2026-05-10 13:08`
- **Bumped version info** ([ed17e3e](git@github.com:thehackersbrain/berserk/commit/ed17e3eed8da12c46029d82d338e5f6d1fed09dc)) - *Gaurav Raj* `2026-05-10 10:03`

### 🔧 Other Changes

- **Removed todo** ([44f2db2](git@github.com:thehackersbrain/berserk/commit/44f2db2d96ce09919a6322de25d7617eb640e2fe)) - *Gaurav Raj* `2026-05-13 14:20`
- **Made docker related changes** ([a02cb44](git@github.com:thehackersbrain/berserk/commit/a02cb44498f206bba50dc0c22e5e9fb1b88d0d5a)) - *Gaurav Raj* `2026-05-13 14:12`
- **Made changes** ([142de74](git@github.com:thehackersbrain/berserk/commit/142de7431774033de2abc96cf3fedc270edbaab6)) - *Gaurav Raj* `2026-05-13 14:00`
- **Removed configs dir** ([eeb2dba](git@github.com:thehackersbrain/berserk/commit/eeb2dbad9911d8319ff7d9ef5b04e762413cec1f)) - *Gaurav Raj* `2026-05-11 02:53`
- **Re-structured some things a bit more x2** ([2cd3fe9](git@github.com:thehackersbrain/berserk/commit/2cd3fe92560b17199b5bb4c9fc706a970b6ea753)) - *Gaurav Raj* `2026-05-10 09:28`
- **Allowed to remove multiple tools per run** ([fb860f6](git@github.com:thehackersbrain/berserk/commit/fb860f6240366bc9ee192c3bfb0a3f6caac9f1d2)) - *Gaurav Raj* `2026-05-10 09:09`
- **Remove redundant code** ([8937fa9](git@github.com:thehackersbrain/berserk/commit/8937fa95d371b04883158b6f6b6448d17fa2c159)) - *Gaurav Raj* `2026-05-10 09:01`
- **Re-structured some things a bit more** ([7e50a37](git@github.com:thehackersbrain/berserk/commit/7e50a3785c4ed97a0c1d9fa20eee536801408b26)) - *Gaurav Raj* `2026-05-10 08:51`
- **Re-structured some things** ([f8ce314](git@github.com:thehackersbrain/berserk/commit/f8ce3146f668b4284b46d67ca77ebaba9f74e490)) - *Gaurav Raj* `2026-05-10 08:39`
- **Cleaned up makefile** ([9b11488](git@github.com:thehackersbrain/berserk/commit/9b11488f848331aa4ec1b9ad297a4bb3763a98f0)) - *Gaurav Raj* `2026-05-10 06:10`

