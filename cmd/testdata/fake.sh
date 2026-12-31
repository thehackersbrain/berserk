#!/bin/bash
# Stands in for every command berserk runs during the end-to-end tests. Each
# fake is a symlink to this file, named after the command (fakes_test.go makes
# them). Exit codes and quirks were copied from the real tools in December 2026:
# npm 12.2, pipx 1.22, cargo 1.101, gem 3.x and pacman 7.
#
# Everything lives under $FAKE, a temp dir of the running test, except
# $FAKE_OPT, which stands in for /opt/berserk ($FAKE_USR is a link to $FAKE/usr):
#   log            one line per command berserk ran
#   fail           glob patterns; a matching command fails
#   failed-logins  sudo commands that asked for a password without a terminal
#   unexpected     commands no fake knows. Any line here fails the test
#   provides       "<source> <package> <command>...", when the names differ
#   latest         "<source> <version>", what upstream has now (default 1.0.0)
#   tags           "<git url> <tag>", what `git ls-remote --tags` lists
#   npm-scripts    npm packages with an install script
#   repo-packages  what pacman's repos have
#   descriptions   "<package> <text>", for `pacman -Si`
#   needed-by      pacman packages that others depend on
#   slow           when it exists, installs and updates take a moment, and note
#                  in `running` when they start (+pipx) and end (-pipx)
#   new-berserk    the berserk that `pacman -Syu` brings
#   aur-updates    what `paru -Qua` lists
#   pacman-owns    "<path below usr> <package>", files that belong to pacman
#   upstream/<repo>  files a git clone or pull brings
#   db/<manager>/<package>  what's installed: "<source> <version> <command>..."
#   usr            stands in for /usr
set -u
name=${0##*/}

asks=yes
if [[ $name == sudo && ${1-} == -n ]]; then # left out of the log
  asks=no
  shift
fi
line=$name
for a in "$@"; do
  if [[ -z $a || $a == *[[:space:]]* ]]; then line+=" '$a'"; else line+=" $a"; fi
done
# sudo already logged what it runs.
[[ -n ${FAKE_AS_ROOT-} ]] || printf '%s\n' "$line" >>"$FAKE/log"

if [[ -f $FAKE/fail ]]; then
  while IFS= read -r pat; do
    # shellcheck disable=SC2053 # a glob on purpose
    if [[ $line == $pat ]]; then
      echo "error: made to fail: $line" >&2
      exit 1
    fi
  done <"$FAKE/fail"
fi

if [[ -e $FAKE/slow && $line != *--list ]]; then
  case $line in
  "pipx install"* | "pipx upgrade-all"* | "cargo install"* | "go install"* | "gem install"* | "gem update"* | "npm install"* | "git clone"* | "git "*" pull"*)
    echo "+$name" >>"$FAKE/running"
    trap 'echo "-$name" >>"$FAKE/running"' EXIT
    sleep 0.05
    ;;
  esac
fi

unexpected() {
  printf '%s (%s)\n' "$line" "$1" >>"$FAKE/unexpected"
  echo "fake $name: $1: $line" >&2
  exit 99
}

die() { # die <exit code> <message>
  echo "$2" >&2
  exit "$1"
}

inside() { # refuse paths outside the test's temp dir
  [[ ($1 == "$FAKE"/* || $1 == "$FAKE_USR"/* || $1/ == "$FAKE_OPT"/*) && $1 != *..* ]] || unexpected "path outside the test dir"
}

# lookup <source> <default package>: sets pkg, bins and version.
lookup() {
  local key rest
  pkg=$2 bins=("$2") version=1.0.0
  if [[ -f $FAKE/provides ]]; then
    while read -r key rest; do
      [[ $key == "$1" ]] || continue
      read -r pkg rest <<<"$rest"
      read -ra bins <<<"$rest"
    done <"$FAKE/provides"
  fi
  if [[ -f $FAKE/latest ]]; then
    while read -r key rest; do
      [[ $key == "$1" ]] && version=$rest
    done <"$FAKE/latest"
  fi
}

record() { # record <manager> <source>
  mkdir -p "$FAKE/db/$1"
  echo "$2 $version ${bins[*]}" >"$FAKE/db/$1/$pkg"
}

put_bins() { # put_bins <dir>
  local b
  mkdir -p "$1"
  for b in "${bins[@]}"; do
    # Both refuse to overwrite what isn't theirs, each in its own way.
    if [[ -e $1/$b ]] && ! grep -q "from $name" "$1/$b"; then
      case $name in
      npm) die 217 "npm error EEXIST: file already exists: $1/$b" ;;
      pipx) echo "File exists at $1/$b, not modifying." >&2 && continue ;;
      esac
    fi
    printf '#!/bin/sh\necho "%s %s from %s"\n' "$b" "$version" "$name" >"$1/$b"
    chmod 755 "$1/$b"
  done
}

forget() { # forget <manager> <package> <bin dir>
  local b
  read -r _ _ rest <"$FAKE/db/$1/$2"
  for b in $rest; do
    grep -qs "from $1" "$3/$b" && rm -f "$3/$b" # only its own
  done
  rm -f "$FAKE/db/$1/$2"
}

installed() { # installed <manager>: package names, one per line
  local f
  for f in "$FAKE/db/$1"/*; do [[ -e $f ]] && echo "${f##*/}"; done
}

upgrade() { # upgrade <manager> <package> <bin dir>: to upstream's latest
  read -r src _ <"$FAKE/db/$1/$2"
  lookup "$src" "$2"
  put_bins "$3"
  record "$1" "$src"
}

commit() { # commit <version>: the commit upstream was at then, 40 characters
  printf '%040d\n' "${1//./}"
}

need_root() { # need_root <exit code> <message>
  [[ -n ${FAKE_AS_ROOT-} ]] || die "$1" "$2"
}

case $name in
sudo)
  if [[ $asks == yes ]] && ! { : </dev/tty; } 2>/dev/null; then
    echo "$line" >>"$FAKE/failed-logins"
  fi
  [[ ${1-} == -v ]] && exit 0
  [[ -n ${1-} && $1 != -* ]] || unexpected "unknown option"
  if [[ ! -e $FAKE/fakes/$1 ]]; then
    # A real tool such as mkdir or install: keep it inside the test dir.
    for a in "${@:2}"; do
      [[ $a == /* || $a == *..* ]] && inside "$a"
    done
  fi
  dir=${*: -1}
  # Root can delete a folder with read-only ones in it.
  [[ $1 != rm || ! -d $dir || -L $dir ]] || chmod -R u+w "$dir"
  dir=${dir%/*}
  # `install -D` makes the folders that are missing.
  while [[ $1 == install && $dir == */* && ! -e $dir ]]; do dir=${dir%/*}; done
  if [[ ($1 == install || $1 == rm || $1 == rmdir || $1 == ln || $1 == mv) && -d $dir && ! -w $dir ]]; then
    # Root can write to a read-only folder.
    chmod u+w "$dir" && "$@"
    code=$?
    chmod u-w "$dir"
    exit $code
  fi
  FAKE_AS_ROOT=1 exec "$@"
  ;;

npm)
  prefix=$FAKE/usr scripts=blocked words=()
  while (($#)); do
    case $1 in
    -g) ;;
    --prefix) prefix=$2 && shift ;;
    --prefix=*) prefix=${1#*=} ;;
    --dangerously-allow-all-scripts) scripts=ran ;;
    --version) echo 12.2.3 && exit ;;
    -*) unexpected "unknown option" ;;
    *) words+=("$1") ;;
    esac
    shift
  done
  [[ $prefix != "$FAKE_USR" ]] || prefix=$FAKE/usr
  inside "$prefix"
  modules=$prefix/lib/node_modules
  if [[ ${words[*]-} == "config get prefix" ]]; then echo "$prefix" && exit; fi
  case ${words[0]-} in install | update | uninstall) ;; *) unexpected "unknown command" ;; esac
  [[ $prefix != "$FAKE/usr" ]] || need_root 243 "npm error code EACCES"

  npm_install() { # npm_install <package without version>
    lookup "$1" "$1"
    [[ $pkg != "$1" || ${bins[0]} != "$1" ]] || bins=("${1##*/}")
    dir=$modules/$1
    rm -rf "$dir" && mkdir -p "$dir" "$prefix/bin"
    if ((${#bins[@]} == 1)); then # both ways are common
      printf '{"name": "%s", "version": "%s", "bin": "%s"}\n' "$1" "$version" "bin/${bins[0]}" >"$dir/package.json"
    else
      printf '{"name": "%s", "version": "%s", "bin": {%s}}\n' "$1" "$version" "$(printf '"%s": "x",' "${bins[@]}" | sed 's/,$//')" >"$dir/package.json"
    fi
    put_bins "$dir/bin"
    for b in "${bins[@]}"; do ln -sf "$dir/bin/$b" "$prefix/bin/$b"; done
    if grep -qxF "$1" "$FAKE/npm-scripts" 2>/dev/null; then
      if [[ $scripts == ran ]]; then
        touch "$dir/built"
      else
        # npm 12 only warns, and exits 0.
        echo "npm warn install-scripts 1 package had install scripts blocked because they are not covered by allowScripts:" >&2
        echo "npm warn install-scripts   $1@$version (install: node-gyp rebuild)" >&2
      fi
    fi
  }

  case ${words[0]-} in
  install)
    ((${#words[@]} > 1)) || unexpected "nothing to install"
    for spec in "${words[@]:1}"; do
      [[ $spec == ?*@* ]] && spec=${spec%@*}
      npm_install "$spec"
    done
    ;;
  update)
    # Without names it takes every global package, pacman's included.
    if ((${#words[@]} == 1)); then
      for f in "$modules"/*/package.json "$modules"/@*/*/package.json; do
        [[ -e $f ]] || continue
        f=${f#"$modules"/}
        words+=("${f%/package.json}")
      done
    fi
    for p in "${words[@]:1}"; do npm_install "$p"; done
    ;;
  uninstall)
    for p in "${words[@]:1}"; do
      [[ $p != ?*@* ]] || die 1 "npm error code ERMARGS
npm error Remove arguments must only contain package names, eg:"
    done
    for p in "${words[@]:1}"; do
      # Not being there isn't an error.
      [[ -d $modules/$p ]] || continue
      for l in "$prefix"/bin/*; do
        [[ $(readlink "$l") == "$modules/$p"/* ]] && rm -f "$l"
      done
      rm -rf "${modules:?}/$p"
    done
    ;;
  esac
  ;;

pipx)
  bin=$HOME/.local/bin venvs=$HOME/.local/share/pipx/venvs
  python=3.14
  venv_python() { # an existing venv keeps its Python
    [[ ! -e $venvs/$pkg ]] || python=$(sed 's/.*"Python \(.*\)\.7".*/\1/' "$venvs/$pkg/pipx_metadata.json")
  }
  describe() { # what pipx and pip leave in the venv
    local info=$venvs/$pkg/lib/python3.14/site-packages
    rm -rf "${venvs:?}/$pkg" && mkdir -p "$info/${pkg//-/_}-$version.dist-info" "$info/dep-1.0.dist-info"
    printf '{"main_package": {"package": "%s", "package_or_url": "%s", "package_version": "%s", "apps": [%s]}, "python_version": "Python %s.7"}\n' \
      "$pkg" "$1" "$version" "$(printf '"%s",' "${bins[@]}" | sed 's/,$//')" "$python" >"$venvs/$pkg/pipx_metadata.json"
    # A dependency from git, to not be mistaken for the package.
    echo '{"url": "https://github.com/o/dep", "vcs_info": {"commit_id": "bad", "vcs": "git"}}' >"$info/dep-1.0.dist-info/direct_url.json"
    [[ $1 != git+* ]] || printf '{"url": "%s", "vcs_info": {"commit_id": "%s", "vcs": "git"}}\n' "${1#git+}" "$(commit "$version")" \
      >"$info/${pkg//-/_}-$version.dist-info/direct_url.json"
  }
  case ${1-} in
  --version) echo 1.22.0 ;;
  environment)
    [[ "$*" == "environment --value PIPX_LOCAL_VENVS" ]] || unexpected "unknown option"
    echo "$venvs"
    ;;
  list)
    [[ ${2-} == --short ]] || unexpected "unknown option"
    for p in $(installed pipx); do
      read -r _ version _ <"$FAKE/db/pipx/$p"
      echo "$p $version"
    done
    ;;
  install)
    shift
    force='' src='' fetch='' preinstalled=()
    while (($#)); do
      case $1 in
      --force) force=1 ;;
      --python) python=${2#python} && shift ;;
      --fetch-python=missing) fetch=1 ;;
      --preinstall) preinstalled+=("$2") && shift ;;
      -*) unexpected "unknown option" ;;
      *) src=$1 ;;
      esac
      shift
    done
    [[ -n $src ]] || unexpected "nothing to install"
    [[ $python == 3.14 || -n $fetch ]] || die 1 "No executable for the provided Python version '$python' found"
    lookup "$src" "${src##*/}"
    if [[ -z $force && -e $FAKE/db/pipx/$pkg ]]; then
      # Does nothing, and exits 0.
      echo "'$pkg' is already installed. Not modifying existing installation."
      exit 0
    fi
    # --force ignores --python, and exits 0.
    venv_python
    put_bins "$bin"
    record pipx "$src"
    describe "$src"
    printf '%s\n' "${preinstalled[@]}" >"$venvs/$pkg/preinstalled"
    ;;
  uninstall)
    [[ -e $FAKE/db/pipx/${2-} ]] || die 1 "Nothing to uninstall for ${2-}"
    forget pipx "$2" "$bin"
    rm -rf "${venvs:?}/$2"
    ;;
  upgrade-all)
    [[ $# == 1 || $2 == --skip && $# -gt 2 ]] || unexpected "unknown option"
    for p in $(installed pipx); do
      [[ " ${*:3} " != *" $p "* ]] || continue
      # New commits seldom come with a new version number, and then it does
      # nothing.
      read -r src _ <"$FAKE/db/pipx/$p"
      [[ $src != git+* ]] || continue
      upgrade pipx "$p" "$bin"
      venv_python
      describe "$src"
    done
    ;;
  upgrade-shared) ;;
  *) unexpected "unknown command" ;;
  esac
  ;;

cargo)
  bin=$HOME/.cargo/bin
  case "$*" in
  --version) echo "cargo 1.101.0" ;;
  "install --list")
    for p in $(installed cargo); do
      read -r _ version rest <"$FAKE/db/cargo/$p"
      echo "$p v$version:"
      printf '    %s\n' $rest
    done
    ;;
  "install-update -a")
    [[ -x $(type -P cargo-install-update) ]] || die 101 "error: no such command: \`install-update\`"
    for p in $(installed cargo); do
      read -r source _ <"$FAKE/db/cargo/$p"
      [[ $source == *://* ]] || upgrade cargo "$p" "$bin" # not without --git
    done
    ;;
  "install --force "* | "install "*)
    p=${*: -1}
    source=$p
    args=("${@:2}")
    [[ ${args[0]} != --force ]] || args=("${args[@]:1}")
    if [[ ${#args[@]} == 5 && ${args[0]} == --git && ${args[2]} == --rev ]]; then
      source=${args[1]}
    elif [[ ${#args[@]} != 1 || $p == -* ]]; then
      unexpected "unknown option"
    fi
    lookup "$source" "$p"
    [[ $source == "$p" || ${args[3]} == "$(commit "$version")" ]] || die 101 "error: revision ${args[3]} not found"
    [[ $p != cargo-update ]] || bins=(cargo-install-update)
    if [[ $2 != --force && -e $FAKE/db/cargo/$pkg ]]; then
      read -r from have _ <"$FAKE/db/cargo/$pkg"
      if [[ "$from $have" == "$source $version" ]]; then
        echo "Ignored package \`$pkg v$have\` is already installed, use --force to override"
        exit 0
      fi
    fi
    put_bins "$bin"
    record cargo "$source"
    ;;
  "uninstall "*)
    [[ -e $FAKE/db/cargo/$2 ]] || die 101 "error: package ID specification \`$2\` did not match any packages"
    forget cargo "$2" "$bin"
    ;;
  *) unexpected "unknown command" ;;
  esac
  ;;

go)
  case ${1-} in
  version)
    if [[ ${2-} == -m ]]; then
      (($# == 3)) && inside "$3"
      [[ -e $3 ]] || die 1 "stat $3: no such file or directory"
      for f in "$FAKE"/db/go/*; do
        read -r p version rest <"$f"
        for b in $rest; do
          [[ -e $3/$b ]] || continue
          printf '%s: go1.27.5\n\tpath\t%s\n\tmod\t%s\t%s\th1:x=\n\tdep\tgithub.com/o/dep\tv9.9.9\th1:y=\n' "$3/$b" "$p" "$p" "v$version"
        done
      done
      exit
    fi
    echo "go version go1.27.5 linux/amd64"
    ;;
  env)
    [[ $* == "env GOBIN GOPATH" ]] || unexpected "only GOBIN and GOPATH are known"
    printf '%s\n' "${GOBIN-}" "${GOPATH:-$HOME/go}"
    ;;
  install)
    (($# == 2)) && [[ $2 == ?*@?* ]] || unexpected "go install needs one package@version"
    p=${2%@*}
    b=$p
    # github.com/o/tool/v2 builds a command called tool.
    [[ ${b##*/} =~ ^v[0-9]+$ ]] && b=${b%/*}
    lookup "$p" "${b##*/}"
    put_bins "${GOBIN:-${GOPATH:-$HOME/go}/bin}"
    record go "$p"
    ;;
  *) unexpected "unknown command" ;;
  esac
  ;;

gem)
  userdir=$HOME/.local/share/gem/ruby/3.4.0
  gemspec() { # an update leaves the old version's behind
    mkdir -p "$userdir/specifications" && touch "$userdir/specifications/$1-$version.gemspec"
  }
  case "$*" in
  --version) echo 3.6.9 ;;
  env) echo "  - USER INSTALLATION DIRECTORY: $userdir" ;;
  "env user_gemhome") echo "$userdir" ;;
  list)
    for p in $(installed gem); do
      read -r _ version _ <"$FAKE/db/gem/$p"
      echo "$p ($version)"
    done
    ;;
  "specification "*)
    [[ -e $FAKE/db/gem/$2 ]] || die 1 "ERROR:  No gem matching '$2 (>= 0)' found"
    read -r _ version rest <"$FAKE/db/gem/$2"
    printf -- '--- !ruby/object:Gem::Specification\nname: %s\nversion: !ruby/object:Gem::Version\n  version: %s\nexecutables:\n' "$2" "$version"
    for b in $rest; do echo "- $b"; done
    ;;
  "install --user-install "*)
    (($# == 3)) || unexpected "one gem at a time"
    lookup "$3" "$3"
    put_bins "$userdir/bin"
    record gem "$3"
    gemspec "$3"
    ;;
  "update --user-install "*)
    (($# == 3)) || unexpected "one gem at a time"
    if [[ -e $FAKE/db/gem/$3 ]]; then
      upgrade gem "$3" "$userdir/bin"
      gemspec "$3"
    else
      echo "Gems not currently installed: $3" # and exits 0
    fi
    ;;
  "uninstall "*)
    [[ $# == 2 || "$2 $3" == "--all --executables" && $# == 4 ]] || unexpected "unknown option"
    p=${*: -1}
    if [[ ! -e $FAKE/db/gem/$p ]]; then
      echo "Gem '$p' is not installed" && exit # with 0
    fi
    specs=("$userdir/specifications/$p"-*.gemspec)
    if (($# == 2 && ${#specs[@]} > 1)); then
      printf 'Select gem to uninstall:\n> Error: must enter a number\n' && exit # also with 0
    fi
    forget gem "$p" "$userdir/bin"
    rm -f "${specs[@]}"
    ;;
  *) unexpected "unknown command" ;;
  esac
  ;;

git)
  dir='' trusted=''
  if [[ ${1-} == -c && $2 == safe.directory=* ]]; then trusted=${2#*=} && shift 2; fi
  if [[ ${1-} == -C ]]; then dir=$2 && shift 2; fi
  # /usr/share/berserk is root's, and git won't read somebody else's repo.
  if [[ $dir == "$FAKE_OPT/.catalog" && -z ${FAKE_AS_ROOT-} && $trusted != "$dir" ]]; then
    die 128 "fatal: detected dubious ownership in repository at '$dir'"
  fi
  edited() { [[ -e $dir/.git/config.yaml ]] && ! diff -q "$dir/config.yaml" "$dir/.git/config.yaml" >/dev/null; }
  keep_config() { [[ ! -e $1/config.yaml ]] || cp "$1/config.yaml" "$1/.git/config.yaml"; } # as committed
  bring() { # bring <url> <dir>: copy upstream's current files
    local repo=${1##*/}
    [[ ! -d $FAKE/upstream/${repo%.git} ]] || cp -R "$FAKE/upstream/${repo%.git}/." "$2/"
  }
  case ${1-} in
  --version) echo "git version 2.52.0" ;;
  clone)
    shift
    branch=''
    if [[ ${1-} == --branch ]]; then branch=$2 && shift 2; fi
    (($# == 2)) && [[ $1 != -* ]] || unexpected "unknown option"
    inside "$2"
    [[ ! -e $2 ]] || die 128 "fatal: destination path '$2' already exists and is not an empty directory."
    [[ -d ${2%/*} && -w ${2%/*} ]] || die 128 "fatal: could not create work tree dir '$2': Permission denied"
    mkdir -p "$2/.git"
    echo "$1 $branch" >"$2/.git/origin"
    lookup "$1" "$1" && commit "$version" >"$2/.git/commit"
    bring "$1" "$2"
    keep_config "$2"
    ;;
  pull)
    [[ $# == 1 || "$*" == "pull --ff-only" ]] || unexpected "unknown option"
    inside "$dir"
    [[ -d $dir ]] || die 128 "fatal: cannot change to '$dir': No such file or directory"
    [[ -d $dir/.git ]] || die 128 "fatal: not a git repository"
    read -r url _ <"$dir/.git/origin"
    if edited; then
      echo "error: Your local changes to the following files would be overwritten by merge: config.yaml" >&2
      exit 1
    fi
    bring "$url" "$dir"
    keep_config "$dir"
    lookup "$url" "$url" && commit "$version" >"$dir/.git/commit"
    ;;
  ls-remote)
    [[ ${GIT_TERMINAL_PROMPT-} == 0 ]] || unexpected "it would ask for a login when a repo is gone"
    shift
    if [[ "${1-} ${2-}" == "--tags --refs" && $# == 3 ]]; then
      while read -r url tag; do
        [[ $url != "$3" ]] || printf '%s\trefs/tags/%s\n' "$(commit 0)" "$tag"
      done < <(cat "$FAKE/tags" 2>/dev/null)
    elif [[ $# == 2 && $1 != -* ]]; then
      lookup "$1" "$1"
      [[ $version != 1.0.0 ]] || lookup "git+$1" "$1" # as pipx calls it
      printf '%s\t%s\n' "$(commit "$version")" "$2"
    else
      unexpected "unknown option"
    fi
    ;;
  remote)
    inside "$dir"
    [[ $* == "remote get-url origin" ]] || unexpected "unknown option"
    read -r url _ 2>/dev/null <"$dir/.git/origin" || die 128 "fatal: not a git repository"
    echo "$url"
    ;;
  diff)
    inside "$dir"
    [[ $* == "diff --quiet HEAD -- config.yaml" ]] || unexpected "unknown option"
    ! edited
    ;;
  rev-parse)
    inside "$dir"
    [[ $* == "rev-parse HEAD" ]] || unexpected "only HEAD is known"
    cat "$dir/.git/commit"
    ;;
  *) unexpected "unknown command" ;;
  esac
  ;;

python3)
  [[ "${*:1:2}" == "-m venv" && $# == 3 ]] || unexpected "only -m venv is known"
  inside "$3"
  mkdir -p "$3/bin"
  ln -sf "$FAKE/fakes/python3" "$3/bin/python"
  ln -sf "$FAKE/fakes/pip" "$3/bin/pip"
  ;;

pip) [[ ${1-} == install ]] || unexpected "unknown command" ;;

pacman)
  op=${1-} names=()
  for a in "${@:2}"; do
    case $a in
    --needed | --noconfirm | --print-format | %n | --) ;;
    -*) unexpected "unknown option" ;;
    *) names+=("$a") ;;
    esac
  done
  in_repos() { grep -qxF -- "$1" "$FAKE/repo-packages" 2>/dev/null; }
  as_root() {
    need_root 1 "error: you cannot perform this operation unless you are root."
    # Two at once don't work.
    mkdir "$FAKE/db.lck" 2>/dev/null || die 1 "error: failed to init transaction (unable to lock database)"
    trap 'rmdir "$FAKE/db.lck"' EXIT
    sleep 0.01
  }
  case $op in
  -Qqo)
    while read -r owned pkg; do
      [[ ${names[0]} != "$FAKE_USR/$owned" ]] || { echo "$pkg" && exit; }
    done < <(cat "$FAKE/pacman-owns" 2>/dev/null)
    die 1 "error: No package owns ${names[0]}"
    ;;
  -Qq)
    [[ -e $FAKE/db/pacman/${names[0]} ]] || die 1 "error: package '${names[0]}' was not found"
    echo "${names[0]}"
    ;;
  -Rsp)
    if [[ -e $FAKE/needed-by ]] && grep -qxF -- "${names[0]}" "$FAKE/needed-by"; then
      echo ":: removing ${names[0]} breaks dependency '${names[0]}' required by other" >&2
      die 1 "error: failed to prepare transaction (could not satisfy dependencies)"
    fi
    echo "${names[0]}"
    ;;
  -Spdd)
    for p in "${names[@]}"; do
      in_repos "${p##*/}" || die 1 "error: target not found: $p"
    done
    printf '%s\n' "${names[@]##*/}"
    ;;
  -Si)
    code=0
    for p in "${names[@]}"; do
      if in_repos "$p"; then
        d=$(sed -n "s/^$p //p" "$FAKE/descriptions" 2>/dev/null)
        printf 'Repository      : extra\nName            : %s\nVersion         : 1.0-1\nDescription     : %s\n\n' "$p" "$d"
        printf 'Repository      : later\nName            : %s\nVersion         : 9.0-1\nDescription     : in a later repo\n\n' "$p"
      else
        echo "error: package '$p' was not found" >&2
        code=1
      fi
    done
    exit $code
    ;;
  -S | -Syu)
    as_root
    if [[ $op == -S ]]; then
      ((${#names[@]})) || unexpected "nothing to install"
    else
      for p in $(installed pacman); do upgrade pacman "$p" "$FAKE/usr/bin"; done
      [[ ! -e $FAKE/new-berserk ]] || mv "$FAKE/new-berserk" "$FAKE/usr/bin/berserk"
    fi
    for p in ${names[@]+"${names[@]}"}; do
      in_repos "${p##*/}" || die 1 "error: target not found: $p"
    done
    for p in ${names[@]+"${names[@]}"}; do
      lookup "${p##*/}" "${p##*/}"
      [[ $p != cargo-update ]] || bins=(cargo-install-update)
      put_bins "$FAKE/usr/bin"
      record pacman "${p##*/}"
    done
    ;;
  -Rns)
    as_root
    for p in "${names[@]}"; do
      [[ -e $FAKE/db/pacman/$p ]] || die 1 "error: target not found: $p"
    done
    for p in "${names[@]}"; do forget pacman "$p" "$FAKE/usr/bin"; done
    ;;
  *) unexpected "unknown operation" ;;
  esac
  ;;

paru)
  [[ -z ${FAKE_AS_ROOT-} ]] || unexpected "paru must never run as root"
  case "$*" in
  --version) echo "paru v2.1.0 - libalpm v16.0.1" ;;
  -Qua) cat "$FAKE/aur-updates" 2>/dev/null ;; # exits 1 when there's nothing
  -Sua) rm -f "$FAKE/aur-updates" ;;
  "-S --aur -- "*) (($# == 4)) || unexpected "one package at a time" ;;
  *) unexpected "unknown operation" ;;
  esac
  ;;

*) unexpected "no such fake" ;;
esac
