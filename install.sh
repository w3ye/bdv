#!/bin/sh
# The installed copy is a launcher; releases and verified payloads are separate
# user-owned directories. "Latest" means the locally published release only.
set -eu

app_dir=${XDG_DATA_HOME:-"$HOME/.local/share"}/bdv
release_dir=${BDV_RELEASE_DIR:-"${XDG_DATA_HOME:-"$HOME/.local/share"}/bdv-releases"}
bin_dir=${BDV_BIN_DIR:-"$HOME/.local/bin"}

error() { printf 'bdv: %s\n' "$*" >&2; }
case $app_dir in
    /*) ;;
    *) error 'HOME or XDG_DATA_HOME must be absolute'; exit 1 ;;
esac

sha256() {
    if command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$1" | cut -d ' ' -f 1
    elif command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | cut -d ' ' -f 1
    else
        error 'SHA-256 tool required (shasum or sha256sum)'
        return 1
    fi
}

release_path() {
    case $1 in
        /*) ;;
        *) error 'BDV_RELEASE_DIR must be an absolute path'; return 1 ;;
    esac
    case $1 in
        *'
'*) error 'release directory cannot contain newlines'; return 1 ;;
    esac
}

platform() {
    case $(uname -s) in
        Darwin) system=darwin ;;
        Linux) system=linux ;;
        *) error 'unsupported operating system'; return 1 ;;
    esac
    case $(uname -m) in
        arm64|aarch64) machine=arm64 ;;
        x86_64|amd64) machine=amd64 ;;
        *) error 'unsupported CPU architecture'; return 1 ;;
    esac
    printf '%s-%s\n' "$system" "$machine"
}

# The state file is replaced atomically, and payload names are content-addressed.
# A failed update never replaces the executable referenced by the old state.
cached_payload() {
    [ -f "$app_dir/current" ] || return 1
    IFS=' 	' read -r old_version old_platform old_digest old_extra < "$app_dir/current" || return 1
    [ -z "$old_extra" ] || return 1
    [ "$old_platform" = "$target" ] || return 1
    case $old_version in ''|*[!A-Za-z0-9._-]*) return 1 ;; esac
    valid_digest "$old_digest" || return 1
    payload=$app_dir/payloads/$old_digest
    [ -f "$payload" ] && [ -x "$payload" ] || return 1
    [ "$(sha256 "$payload")" = "$old_digest" ]
}

valid_digest() {
    [ "${#1}" -eq 64 ] || return 1
    case $1 in *[!0123456789abcdef]*) return 1 ;; esac
}

# Publishing is the only way this local channel advances. Build from the
# checkout containing this script; publish the immutable artifact first and
# atomically replace latest.txt only after its checksum is known.
publish() (
    set -eu
    release_path "$release_dir" || exit 1
    checkout=$(CDPATH= cd "$(dirname "$0")" && pwd -P)
    mkdir -p "$release_dir"
    chmod 700 "$release_dir"
    lock=$release_dir/.publish-lock
    attempts=0
    until mkdir "$lock" 2>/dev/null; do
        attempts=$((attempts + 1))
        [ "$attempts" -lt 60 ] || { error 'publish lock unavailable'; exit 1; }
        sleep 1
    done
    build_tmp=
    manifest_tmp=
    cleanup() {
        [ -z "$build_tmp" ] || rm -f "$build_tmp"
        [ -z "$manifest_tmp" ] || rm -f "$manifest_tmp"
        rmdir "$lock"
    }
    trap cleanup EXIT
    trap 'exit 1' HUP INT TERM
    build_tmp=$(mktemp "$release_dir/.build.XXXXXXXX")
    GOOS=${target%-*} GOARCH=${target#*-} go build -C "$checkout" -o "$build_tmp" ./cmd/bdv
    digest=$(sha256 "$build_tmp")
    valid_digest "$digest" || { error 'cannot hash built executable'; exit 1; }
    artifact=bdv-$target-$digest
    if [ -f "$release_dir/$artifact" ] && [ "$(sha256 "$release_dir/$artifact")" = "$digest" ]; then
        rm -f "$build_tmp"
    else
        chmod 700 "$build_tmp"
        mv -f "$build_tmp" "$release_dir/$artifact"
    fi
    build_tmp=
    manifest_tmp=$(mktemp "$release_dir/.latest.XXXXXXXX")
    printf 'bdv-release-v1\n%s\n%s %s %s\n' "$digest" "$target" "$artifact" "$digest" > "$manifest_tmp"
    chmod 600 "$manifest_tmp"
    mv -f "$manifest_tmp" "$release_dir/latest.txt"
    manifest_tmp=
    printf 'Published local %s release %s\n' "$target" "$digest"
)

# Subshell confines the lock and traps to one update attempt, not the executed app.
refresh() (
    set -eu
    release_path "$1" || exit 1
    lock=$app_dir/.update-lock
    attempts=0
    until mkdir "$lock" 2>/dev/null; do
        attempts=$((attempts + 1))
        if [ "$attempts" -ge 60 ]; then
            error 'update lock unavailable (remove stale .update-lock only when no bdv is updating)'
            exit 1
        fi
        sleep 1
    done
    manifest_tmp=
    payload_tmp=
    state_tmp=
    cleanup() {
        [ -z "$manifest_tmp" ] || rm -f "$manifest_tmp"
        [ -z "$payload_tmp" ] || rm -f "$payload_tmp"
        [ -z "$state_tmp" ] || rm -f "$state_tmp"
        rmdir "$lock"
    }
    trap cleanup EXIT
    trap 'exit 1' HUP INT TERM
    manifest_tmp=$(mktemp "$app_dir/.release.XXXXXXXX")
    if ! cp "$1/latest.txt" "$manifest_tmp"; then
        error 'local release manifest unavailable'
        exit 1
    fi
    if [ "$(wc -c < "$manifest_tmp")" -gt 65536 ]; then
        error 'release manifest exceeds 64 KiB'
        exit 1
    fi
    found=0
    {
        IFS= read -r header || exit 1
        [ "$header" = 'bdv-release-v1' ] || { error 'invalid release manifest header'; exit 1; }
        IFS= read -r version || exit 1
        case $version in ''|*[!A-Za-z0-9._-]*) error 'invalid release version'; exit 1 ;; esac
        while IFS=' 	' read -r entry artifact digest extra || [ -n "$entry" ]; do
            [ -n "$entry" ] && [ -n "$artifact" ] && [ -n "$digest" ] && [ -z "$extra" ] || {
                error 'invalid release manifest row'; exit 1;
            }
            case $entry in
                darwin-arm64|darwin-amd64|linux-arm64|linux-amd64) ;;
                *) error 'invalid release platform'; exit 1 ;;
            esac
            case $artifact in
                ''|.*|*..*|*[!A-Za-z0-9._-]*) error 'invalid artifact filename'; exit 1 ;;
            esac
            valid_digest "$digest" || { error 'invalid release SHA-256'; exit 1; }
            if [ "$entry" = "$target" ]; then
                [ "$found" -eq 0 ] || { error 'duplicate release platform'; exit 1; }
                found=1
                release_artifact=$artifact
                release_digest=$digest
            fi
        done
    } < "$manifest_tmp"
    [ "$found" -eq 1 ] || { error "no release for $target"; exit 1; }
    if cached_payload; then
        if [ "$old_version" = "$version" ]; then
            [ "$old_digest" = "$release_digest" ] || {
                error 'release version was republished with a different hash'; exit 1;
            }
            return 0
        fi
    fi
    payload_tmp=$(mktemp "$app_dir/.payload.XXXXXXXX")
    if ! cp "$1/$release_artifact" "$payload_tmp"; then
        error 'local release artifact unavailable'
        exit 1
    fi
    if [ "$(sha256 "$payload_tmp")" != "$release_digest" ]; then
        error 'artifact SHA-256 mismatch'
        exit 1
    fi
    chmod 700 "$payload_tmp"
    mv -f "$payload_tmp" "$app_dir/payloads/$release_digest"
    payload_tmp=
    state_tmp=$(mktemp "$app_dir/.current.XXXXXXXX")
    printf '%s %s %s\n' "$version" "$target" "$release_digest" > "$state_tmp"
    mv -f "$state_tmp" "$app_dir/current"
    state_tmp=
)

target=$(platform) || exit 1

case ${0##*/} in
    bdv)
        if [ -f "$app_dir/source" ]; then
            IFS= read -r release_dir < "$app_dir/source" || release_dir=
        else
            release_dir=
        fi
        # A failed check is never reported as an up-to-date launch.
        if ! refresh "$release_dir"; then
            if cached_payload; then
                error "warning: local release check failed; using cached $old_version"
            else
                error 'no verified cached release available'
                exit 1
            fi
        fi
        if ! cached_payload; then
            error 'verified payload unavailable after release check'
            exit 1
        fi
        exec "$payload" "$@"
        ;;
    *)
        case ${1:-} in
            '') publish ;;
            --publish) publish; exit 0 ;;
            --install) ;;
            *) error 'usage: ./install.sh [--publish|--install]'; exit 1 ;;
        esac
        release_path "$release_dir" || exit 1
        case $bin_dir in
            /*) ;;
            *) error 'HOME or BDV_BIN_DIR must be absolute'; exit 1 ;;
        esac
        mkdir -p "$app_dir/payloads" "$bin_dir"
        chmod 700 "$app_dir" "$app_dir/payloads"
        # Bootstrap is verified before publishing either config or launcher.
        refresh "$release_dir" || { error 'bootstrap failed; no launcher installed'; exit 1; }
        source_tmp=$(mktemp "$app_dir/.source.XXXXXXXX")
        printf '%s\n' "$release_dir" > "$source_tmp"
        chmod 600 "$source_tmp"
        mv -f "$source_tmp" "$app_dir/source"
        launcher_tmp=$(mktemp "$bin_dir/.bdv.XXXXXXXX")
        cp "$0" "$launcher_tmp"
        chmod 700 "$launcher_tmp"
        mv -f "$launcher_tmp" "$bin_dir/bdv"
        printf 'Installed verified bdv in %s (launcher: %s/bdv).\n' "$app_dir" "$bin_dir"
        ;;
esac
