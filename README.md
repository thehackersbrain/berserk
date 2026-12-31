# berserk

The default package manager for Berserk Arch: system packages, the AUR and security tools.

It works on top of `pacman`: `berserk install` takes security tools from a curated catalog, installed from their original sources, and everything else from pacman's repos or the AUR. `berserk update` updates all of it.

---

## Install

On Berserk Arch, berserk comes preinstalled from the `berserkarch-core` repo (`/usr/bin/berserk`) and is updated with `sudo pacman -Syu`. It replaces the retired `btweak`: `btweak fix` is now [`berserk fix`](#usage).

```bash
sudo pacman -S berserk
berserk sync
```

berserk runs only on Arch Linux and Arch-based distros. Anywhere else, every command stops with an error; [v0.2.7](https://github.com/thehackersbrain/berserk/releases/tag/v0.2.7) was the last release that ran on Kali, Parrot and Debian.

On other Arch-based systems, build it yourself:

```bash
git clone https://github.com/thehackersbrain/berserk
cd berserk
make install   # installs the binary to /usr/local/bin
berserk sync   # clones the tools catalog to /usr/share/berserk
```

or with go

```bash
go install -v github.com/thehackersbrain/berserk@latest
```

Or do it by hand:

```bash
go build -o berserk .
sudo install -m 0755 berserk /usr/local/bin/
sudo install -d /usr/share/berserk
berserk sync
```

### Dependencies

Make sure these are installed

```bash
sudo pacman -Syy rust cargo nodejs npm ruby git python-pipx go pkgconf openssl base-devel cmake make --noconfirm
```

`berserk` reads its config directory on every invocation. By default that's
`/usr/share/berserk`; override with `--config <dir>`. The directory holds:

- `config.yaml` — runtime knobs (see [Configuration](#configuration))
- `profiles.yaml` — declarations of available profiles
- `categories.yaml` — declarations of available categories
- `catalog.yaml` — optional; `min_berserk: 0.8.0` is the oldest berserk that can use this catalog. An older one stops and asks to be updated first
- `packages/*.yaml` — tool catalog entries (any number of files, all merged)
- `containers/*.yaml` — Docker container catalog (for `berserk run` and `berserk list -d`)

Every `*.yaml`/`*.yml` under `packages/` is merged at load time, so you can split
however the maintainer prefers. The `containers/` subdirectory is read separately
by the `run`, `search` and `list -d` commands and is not part of the tool registry.
Each file is a flat list of containers:

```yaml
- name: kali-cli
  description: Official Kali Linux container with full toolset
  category: [linux-cli]          # should reference categories.yaml (warned if not)
  command: docker pull kalilinux/kali-rolling
  run: docker run -it --rm kalilinux/kali-rolling /bin/bash
  runtime_comments: []
```

Container names must be unique across all files. The older group-based format
(entries with nested `containers:`/`categories:`) is rejected; run `berserk sync`
to get the current catalog.

- configs [repo](https://github.com/berserkarch/berserk-repo)

## Configuration

Your settings go in `~/.config/berserk/config.yaml`, a single flat-keyed YAML
file (no `config:` wrapper). Every key is optional: what you leave out comes from
the catalog's own `/usr/share/berserk/config.yaml`, then from the defaults below.
Don't edit the catalog's file, because `berserk sync` updates it with git, and
your changes can block that. With `--config <dir>`, only the `config.yaml` in that
directory is read. Environment variables such as `$GITHUB_TOKEN` are expanded in
these files, but not in the catalog files.

```yaml
# ~/.config/berserk/config.yaml
github_token:    ghp_xxxxxxxxxxxx       # default: ""  (env GITHUB_TOKEN wins)
install_dir:     /usr/local/bin         # default: /usr/local/bin
parallel:        true                   # default: false
verbose:         false                  # default: false
docker_data_dir: ~/berserk              # default: ~/berserk
```

| key | type | default | effect |
| --- | --- | --- | --- |
| `github_token` | string | `""` | Auth token used by the `binary` installer's GitHub Release downloader (raises the unauthenticated 60 req/h rate limit). `$GITHUB_TOKEN` in the env overrides this — convenient for CI without leaking the token into config files. |
| `install_dir` | string | `/usr/local/bin` | Where the `binary` installer drops downloaded executables. Created if missing, and written with `sudo install` when it isn't yours. A leading `~/` is your home. |
| `parallel` | bool | `false` | Install and update up to four tools at a time. pacman, npm, gem and `custom` scripts still run one by one each. |
| `verbose` | bool | `false` | Print each command (`pipx install ...`, `cargo install ...`) before running it. The output of the commands themselves is always shown. |
| `docker_data_dir` | string | `~/berserk` | Root directory for container volume mounts. The container catalog references `~/btweak/{containers,docker}/...` paths (the Python predecessor's layout); berserk rewrites the `~/btweak/` prefix to `<docker_data_dir>/` at runtime. Set this to relocate persistent container data — e.g. to a non-home volume or shared mount. Leading `~/` is expanded against `$HOME`; absolute paths are used as-is. `berserk --docker-clean` deletes `<docker_data_dir>/{docker,containers}`. |

Global flags that aren't in `config.yaml`:

- `--config <dir>` — override the config directory (default `/usr/share/berserk`).
- `--yes` / `-y` — auto-confirm pacman prompts (`--noconfirm`). Off by default so pacman can still prompt on conflicts. AUR packages always ask, even with `-y`. `self-update` always asks before a system update, even with `-y`.
- `NO_COLOR=1` — disable ANSI colors (env var).

## Quick start

```bash
berserk doctor                 # verify backends, fix PATH, set up /opt/berserk for git tools
berserk sync                   # fetch the latest curated tools catalog
berserk list                   # browse the curated tools
berserk list -d                # browse the Docker container catalog
berserk install --profile ad-attacks
berserk install -c recon,web   # every tool tagged recon or web
berserk install nuclei httpx ffuf
berserk update                 # full update: news, pacman -Syu, AUR, the catalog, then your tools
berserk install nxc            # aliases supported (nxc → netexec)

berserk run kali-cli                       # run a container (replaces process via syscall.Exec)
berserk run tor-browser -t                 # run in a new kitty terminal window
berserk run kali-cli -f "--rm --name k1"   # inject extra flags after "docker run"
berserk search kali                        # search tools AND containers by name
berserk --docker-clean                     # nuke all containers/images + ~/berserk/{docker,containers}
```

## Usage

```
berserk install [tool...]            install by name: the catalog first, then pacman's repos, then the AUR
                                     (AUR packages always ask first; --no-aur leaves the AUR out)
berserk install --profile <name>     install all tools in a profile
berserk install -c <cat>[,<cat>...]  install all tools in one or more categories (--category)
berserk install --all                install everything
berserk install --source ...         compile upstream's newest commit instead of downloading a release
                                     (only for tools whose entry says how: see `search info`)
berserk install --dry-run ...        preview without installing
berserk update [tool...]             update specific tools (only installed ones)
berserk update --profile <name>      update the installed tools of a profile
berserk update                       full update: news, `pacman -Syu`, AUR (--no-aur skips it), the catalog, then your tools
berserk update --tools               only the catalog and the tools berserk installed, not the system
berserk remove <tool>                remove a tool, also one that has left the catalog
berserk list [-p] [-c] [-d]          list tools, profiles (-p), categories (-c), or Docker containers (-d)
berserk search [query] [filters]     ranked search across name/alias/category/desc + Docker containers by name
                  [-c CAT]             filter tools and Docker containers by category (exact, case-insensitive)
                  [-b INSTALLER]       filter by installer
                  [-p PROFILE]         search within a profile
                  [-i]                 only show installed tools
                  [--available]        only show tools not yet installed
                  [-n LIMIT]           limit the number of results
berserk search info <tool>           show source, repo, installer for a tool (note: subcommand of search)
berserk run <container> [-t] [-f F]  run a Docker container from the catalog (-t = new kitty terminal, -f = extra docker run flags)
berserk sync                         sync tools catalog (clone if absent, pull if present)
berserk doctor                       verify all backends, fix PATH, install helpers, create /opt/berserk;
                                     also reports a stale pacman lock and the Berserk Arch signing key
berserk fix --db-lck                 remove a stale /var/lib/pacman/db.lck (refused while pacman runs)
berserk fix --keyring                rebuild pacman's keyring and trust the Berserk Arch key (-g/--gpg alias; -n = dry run)
berserk testing [enable|disable]     turn the opt-in testing repo on or off (no argument = status; -n = dry run)
berserk self-update                  update berserk itself: offers `sudo pacman -Syu` when a pacman package owns it,
                                     otherwise downloads the latest GitHub release
berserk --docker-clean               stop all containers, rmi all images, prune, delete ~/berserk/{docker,containers}
berserk --version
```

Operations that need root (system-package installs, `/usr/local/bin` writes, `berserk sync`, `berserk fix`) shell out to `sudo` directly; if you're already root or `sudo` is unavailable, run those commands as root. See [Configuration](#configuration) for global flags and `config.yaml` keys.

## Profiles & categories

Profiles and categories are **declared** in `profiles.yaml` and
`categories.yaml`. Tools and Docker containers opt into them by listing their names:

```yaml
# profiles.yaml
profiles:
  - name: ad-attacks
    description: "Active Directory attacks and lateral movement"
    packages: [smbclient, krb5] # pacman packages, without a tool entry
  - name: red-team
    description: "Composed engagement profile"
    includes: [ad-attacks, web, post-exploitation, credentials] # rolls up members

# categories.yaml
categories:
  - name: ad
    description: "Active Directory"
  - name: lateral-movement
    description: "Lateral movement techniques"

# tools.yaml
tools:
  - name: netexec
    description: "..."
    category: [ad, lateral-movement, recon] # must reference categories.yaml
    profiles: [ad-attacks] # must reference profiles.yaml
    installer: pipx
    repo: Pennyw0rth/NetExec
    depends: # optional build/runtime deps
      arch: [openssl, pkgconf]
```

`packages` works in both files. It's for tools that pacman keeps current enough:
each one counts as a `system` tool in that profile or category, with pacman's
description. A package can be in several lists, but one that also has a tool entry
is an error. Only pacman's repos are used, not the AUR.

Validation enforces the contract: an entry referencing an undeclared profile
or category, or a profile including an undeclared profile, is a hard error.
This applies to both tools and Docker containers.

Run `berserk list --profiles` to see all declared profiles with their resolved
member counts.

## Adding a tool

Edit any tool yaml file under `packages/` in your config dir (`packages/tools.yaml`, or a category-split file like `packages/ad.yaml`). Each entry needs at minimum `name` and `installer`. Per-installer requirements:

| installer | required                                           | example                                                        |
| --------- | -------------------------------------------------- | -------------------------------------------------------------- |
| `pipx`    | `repo` or `package`                                | `repo: fortra/impacket`                                        |
| `go`      | `repo` or `package`                                | `repo: projectdiscovery/nuclei/v3/cmd/nuclei`                  |
| `cargo`   | (`package` defaults; `repo` builds from git)       | `package: rustscan`                                            |
| `gem`     | (`package` defaults)                               | `package: evil-winrm`                                          |
| `npm`     | (`package` defaults)                               | `package: "@openai/codex@latest"`                              |
| `binary`  | `repo` (`asset_pattern` defaults to the name)      | `repo: BishopFox/sliver`, `asset_pattern: sliver-client_linux` |
| `system`  | `arch_package` (default: name)                     |                                                                |
| `git`     | `repo`                                             | `repo: flangvik/SharpCollection`                               |
| `custom`  | `steps`                                            | see [custom steps](#custom-steps)                              |

Optional fields: `description`, `category` (list, must exist in categories.yaml), `profiles` (list, must exist in profiles.yaml), `aliases` (list), `python_version` (pipx-only, e.g. `"3.13"`, for tools that don't work with Arch's Python; pipx downloads it if needed), `branch` (git, defaults to the repo's default branch; for `custom`, see [below](#updating-and-removing-custom-tools)), `entry_scripts` (git-only, list of script filenames to expose as shims), `runtime` (git-only, required when `entry_scripts` is set; currently `python`), `pip_deps` (git and pipx, extra pip packages the tool needs but doesn't ask for), `depends` (`arch: [...]`, pacman packages to install first), `bins` (list of the commands the tool installs, see [below](#checking-the-result)), `root` (see [below](#tools-that-run-with-sudo)), `source` (see [below](#compiling-instead-of-downloading)), `remove_steps` (see [below](#updating-and-removing-custom-tools)). The older `debian_package` and `depends.debian` fields are ignored.

#### git + Python script tools

For repos that are bare Python scripts rather than installable packages, set `entry_scripts` and `runtime: python`. After cloning, berserk creates an isolated virtualenv at `/opt/berserk/venvs/<name>`, installs deps from `requirements.txt` (if present) and any explicit `pip_deps` (additive), then writes one bash shim per entry to `/opt/berserk/bin/<script-without-extension>`:

```yaml
# single script
- name: targetedkerberoast
  installer: git
  repo: ShutdownRepo/targetedKerberoast
  entry_scripts: [targetedKerberoast.py]
  runtime: python

# multiple scripts (e.g. PKINITtools)
- name: pkinittools
  installer: git
  repo: dirkjanm/PKINITtools
  entry_scripts: [gettgtpkinit.py, gets4uticket.py, getnthash.py]
  runtime: python
  # pip_deps: [minikerberos, impacket]   # additive on top of requirements.txt
```

Each script gets its own shim: `gettgtpkinit.py` → `/opt/berserk/bin/gettgtpkinit`. `berserk doctor` adds `/opt/berserk/bin` to `PATH`. On `berserk update <name>`, deps are refreshed inside the existing venv. On `berserk remove <name>`, the clone, venv, and all shims are removed.

#### binary tools

berserk downloads one file from the latest GitHub release: the one whose name contains `asset_pattern`. With a `*` the pattern has to match the whole name, for names with a version in the middle:

```yaml
- name: frp
  installer: binary
  repo: fatedier/frp
  asset_pattern: "frp_*_linux_amd64.tar.gz"
  bins: [frpc, frps]
```

`bins` are the programs to take out of the archive; without it, that's one with the tool's own name. berserk unpacks `.zip`, `.tar` with gzip, xz, bzip2 or zstd, and single programs, compressed or not. It never picks checksums, signatures, or packages such as `.deb`.

AppImages work the same way:

```yaml
- name: pebear
  installer: binary
  repo: hasherezade/pe-bear
  asset_pattern: "*.AppImage"
  bins: [pebear]
  depends:
    arch: [fuse3]
```

The AppImage is installed as one file, named after the command. berserk also takes the menu entry and icons out of it, puts them in `/usr/local/share`, and removes them with the tool. If a release has AppImages for several architectures, name the right one in the pattern (`"*x86_64.AppImage"`). Most AppImages need `fuse3` to start; older ones need `fuse2`.

`env` has variables the tool always starts with, and `vm_env` those it needs only in a virtual machine:

```yaml
- name: en-croissant
  installer: binary
  repo: franciscoBSalgueiro/en-croissant
  asset_pattern: "*_amd64.AppImage"
  vm_env:
    WEBKIT_DISABLE_DMABUF_RENDERER: "1"
```

The command is then a small script that sets them and starts the program, which is in `/usr/local/lib/berserk`. A variable the user has set already stays as it is. When they change in the catalog, `berserk update` applies that without a new download. Only `binary` tools can have them; for others they're ignored.

#### npm tools

npm tools are installed in `~/.local`, without root, so they stay out of pacman's `/usr`. Their install scripts always run: npm 12 skips them by default, which leaves some tools without parts they need.

#### custom steps

`steps` is a list of shell commands for tools no other installer can handle:

```yaml
- name: mytool
  installer: custom
  steps:
    - dir=$(mktemp -d)
    - curl -fsSL https://example.com/mytool.tar.gz | tar -xz -C "$dir"
    - sudo install -m 755 "$dir/mytool" /usr/local/bin/mytool
    - rm -rf "$dir"
  bins: [mytool]
```

All steps run in one bash, so variables, functions and `cd` carry over to the next step. The first command that fails stops the install, also inside a pipe (`set -eo pipefail`), and the error says which step it was. Use `|| true` for a command that may fail. `exit 0` before the last step counts as a failure too, because the rest didn't run.

#### updating and removing custom tools

```yaml
- name: mytool
  installer: custom
  repo: owner/mytool             # where to look for a new version
  steps: [...]
  remove_steps:
    - sudo rm -f /usr/local/bin/mytool
  bins: [mytool]
```

With `repo`, the full update runs `steps` again when there's a new version: a new latest release, or a new version tag (`v1.2`, `1.2.3`) if the project makes no releases. Set `branch` as well to follow that branch's commits instead. Without `repo`, the full update only lists the tool, with the command that updates it.

`remove_steps` undo the install, and run the same way as `steps`. They also run when part of the tool is already gone, so use `rm -f`. Without them, `berserk remove` says which files to delete by hand.

#### checking the result

`bins` names the commands a tool installs, which often aren't its catalog name: `ligolo-ng` installs `proxy`. With it, berserk checks after an install or `berserk update <name>` that they're there. If one is missing, the install fails and isn't recorded. If your shell wouldn't find a command, or would run another copy first, berserk warns you.

#### tools that run with sudo

`sudo` doesn't look in your home directory or in `/opt/berserk/bin`. With `root: true`, each command in `bins` gets a link in `/usr/local/bin`, so `sudo responder` works:

```yaml
- name: responder
  installer: pipx
  repo: lgandx/Responder
  bins: [responder]
  root: true
```

Links follow the entry on every update, and go away with the tool. berserk doesn't replace a file it didn't make: the install then ends with an error that names it. `binary` and `system` tools are where `sudo` looks already.

#### compiling instead of downloading

`source` is a second way to install a tool, by compiling upstream's newest commit, which can be ahead of the latest release:

```yaml
- name: ffuf
  installer: binary
  repo: ffuf/ffuf
  asset_pattern: "ffuf_*_linux_amd64.tar.gz"
  bins: [ffuf]
  source:
    installer: go
    package: github.com/ffuf/ffuf/v2@master
```

`berserk install --source ffuf` uses it. berserk remembers the choice, and updates build the tool again when there's a new commit. `berserk install ffuf` goes back to the release. The block takes the same fields as an entry with that installer: `go`, `cargo`, `git`, `pipx` or `custom`. It needs a `repo`, except for go packages on GitHub and the like, and follows `branch`, the `@branch` of the go package, or the default branch.

#### changing a tool's installer

An entry can change its `installer`. The next install or update then installs the tool the new way and removes the old copy. A pacman package that others need stays. If the entry was `custom`, keep its `remove_steps`, so berserk can remove the old copy.

See `configs/packages/tools.yaml.example` for a worked entry per installer.

`berserk` validates the merged tool registry on every load — malformed entries, duplicate tool names, alias collisions, and references to undeclared profiles/categories all fail fast.

## Adding a container

Edit any YAML under `containers/` in your config dir. The catalog is a flat
list of containers. Each entry must reference valid categories from
`categories.yaml`:

```yaml
- name: kali-cli
  description: "Official Kali Linux container with full toolset"
  category: ["linux-cli"]
  command: "docker pull kalilinux/kali-rolling"
  run: "docker run -it --rm --network host --name kali -v ~/berserk/containers/kali/:/root/data kalilinux/kali-rolling /bin/bash"
  runtime_comments:
    - "- A local volume is mounted - Host: ~/berserk/containers/kali -- Container: /root/data"

- name: tor-browser
  description: "Tor Browser in a container"
  category: ["linux-gui"]
  command: "docker pull domistyle/tor-browser"
  run: "docker run --rm -e DISPLAY=$DISPLAY -v /tmp/.X11-unix:/tmp/.X11-unix domistyle/tor-browser"
```

Path rewriting: any `~/btweak/containers/` or `~/btweak/docker/` in a `run`
command is rewritten to `~/berserk/` at runtime (eases migration from the
Python predecessor). `~` is expanded to `$HOME` before exec, but `$(pwd)`,
`$DISPLAY`, `$HOME`, etc. are left intact and resolved by `/bin/sh -c`. Volume
host-paths from `-v` flags are auto-`MkdirAll`'d before exec (paths containing
`$` are skipped — the shell creates those targets itself).

`berserk run <name>` does a case-insensitive substring match, prefers an exact
name match when multiple containers match, and errors out if the catalog's
`run` is empty or `-f` can't find a literal `docker run` to inject flags after.
Use `-t` to launch in a new kitty terminal window instead of replacing the
current process via `syscall.Exec`.

`berserk list -d` displays the container catalog in a tabular format, showing
the name, assigned categories, and description for each entry.


## How install detection works

`berserk` records every successful install in a state file at
`$XDG_STATE_HOME/berserk/installed.yaml` (default
`~/.local/state/berserk/installed.yaml`). `list`, `search --installed`,
and `search --available` read this file as the source of truth — that's
how a tool like `impacket` (whose binaries are `smbserver.py`,
`secretsdump.py`, etc., never `impacket` on PATH) is correctly reported
as installed once berserk has installed it. PATH lookup is kept as a
fallback so tools you installed before berserk knew about them still register.

`git`-installer tools have no PATH fallback at all — a cloned repo never
puts a binary on PATH. The state file is the sole source of truth for them.
Repos cloned manually into `/opt/berserk` before berserk knew about them
will not appear as installed until berserk installs them itself.

## Installing from the AUR

A name that isn't in the catalog is looked up in pacman's repos, then in the AUR.
AUR packages are user-submitted and nobody reviews them, so berserk shows the
maintainer, votes and last update and asks before each one, even with `--yes`.
[paru](https://github.com/Morganamilo/paru) then shows the PKGBUILD and builds it
as your user. berserk refuses to build AUR packages as root.

## Config refresh at login

qt5ct and qt6ct keep their whole config in your home, so new defaults from a
package never reach it. The berserk package runs `berserk refresh-configs` at
login: if your copy is still the unedited default, it follows the new one. A file
you've edited is never touched. To turn it off:
`systemctl --user mask berserk-refresh-configs`.

## How update works

`berserk update` (no args) updates everything, in this order:

1. Shows Arch Linux and Berserk Arch news since the last update, and lets you stop there.
2. Runs `sudo pacman -Syu`. If it fails or you cancel it, the update stops here.
3. Lists AUR updates and asks before handing them to `paru -Sua`. This always asks,
   even with `--yes`; without a terminal they are only listed. `--no-aur` skips it.
4. Updates the tools catalog, as `berserk sync` does. If that fails, it goes on with the one that's there.
5. Updates the tools berserk installed.

If step 2 brought a new berserk, that one does the last two steps.

Only step 5 needs a catalog. If berserk can't use it, because it's missing, broken or made for a newer berserk, the steps before it still run and the update ends with an error about the tools.

`berserk update --tools` runs only steps 4 and 5. Step 5 runs the backends side by side, at most four things at a time:

- `pipx upgrade-all`, for tools from PyPI. Tools from a git repo are reinstalled when the repo has new commits
- `cargo install-update -a`, from the `cargo-update` package. Without it, only berserk's own cargo tools are updated
- `gem update --user-install <pkg>` for every gem-installed tool tracked in state
- `npm install -g --prefix ~/.local <pkg>` for every npm-installed tool tracked in state. A copy that berserk 0.5.0 or older put in `/usr` is removed once the new one is installed, unless it belongs to a pacman package
- `go install <pkg>@latest` for every go-installed tool tracked in state
- `git pull --ff-only` in `/opt/berserk/<name>` for every git-installed repo tracked in state
- `binary` tools are downloaded again when the project's latest release changed
- `custom` tools with a `repo` run their steps again for a new version; the others are listed

Per-tool updates (`berserk update <name>`) re-run the appropriate install/upgrade
command at latest. Use `berserk update --backend <pipx|cargo|gem|npm|go|git|binary|custom>` to
narrow the no-arg sweep to a single backend.
