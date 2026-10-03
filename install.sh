#!/bin/sh
# Install from an explicitly trusted HTTPS release manifest; the installed copy
# is the launcher, while immutable verified payloads live under XDG_DATA_HOME.
set -eu

app_dir=${XDG_DATA_HOME:-"$HOME/.local/share"}/bdv
bin_dir=${BDV_BIN_DIR:-"$HOME/.local/bin"}

error() { printf 'bdv: %s\n' "$*" >&2; }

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

# Restrict the manifest authority to an HTTPS host (possibly with a port).
# Artifacts are filenames resolved against this same HTTPS directory.
manifest_base() {
    case $1 in
        https://*/*) ;;
        *) error 'BDV_RELEASE_MANIFEST must be an HTTPS URL with a path'; return 1 ;;
    esac
    url_rest=${1#https://}
    authority=${url_rest%%/*}
    case $authority in
        ''|*[!A-Za-z0-9.:-]*|.*|*..) error 'invalid release host'; return 1 ;;
    esac
    path=${url_rest#*/}
    case $path in
        ''|*[!A-Za-z0-9._/-]*|../*|*/../*|*/../|./*|*/./*|*/./) error 'invalid release URL path'; return 1 ;;
    esac
    printf '%s\n' "${1%/*}"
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

fetch() {
    # No redirects, untrusted URL schemes, curl config, or disabled TLS checks.
    if [ -n "${BDV_CA_BUNDLE:-}" ]; then
        curl -q --fail --silent --show-error --proto '=https' --connect-timeout 5 --max-time 30 \
            --cacert "$BDV_CA_BUNDLE" --output "$2" "$1"
    else
        curl -q --fail --silent --show-error --proto '=https' --connect-timeout 5 --max-time 30 \
            --output "$2" "$1"
    fi
}

# Subshell confines the lock and traps to one update attempt, not the executed app.
refresh() (
    set -eu
    base=$(manifest_base "$1") || exit 1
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
    fetch "$1" "$manifest_tmp" || exit 1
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
    fetch "$base/$release_artifact" "$payload_tmp" || exit 1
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
        if [ ! -f "$app_dir/source" ]; then
            error 'missing configured release source; reinstall with BDV_RELEASE_MANIFEST'
            exit 1
        fi
        IFS= read -r manifest_url < "$app_dir/source" || exit 1
        # A failed check is never reported as an up-to-date launch.
        if ! refresh "$manifest_url"; then
            if cached_payload; then
                error "warning: release check failed; using cached $old_version"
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
        manifest_url=${BDV_RELEASE_MANIFEST:-}
        [ -n "$manifest_url" ] || {
            error 'set BDV_RELEASE_MANIFEST to the trusted HTTPS release manifest URL'; exit 1;
        }
        manifest_base "$manifest_url" >/dev/null || exit 1
        mkdir -p "$app_dir/payloads" "$bin_dir"
        chmod 700 "$app_dir" "$app_dir/payloads"
        # Bootstrap is verified before publishing either config or launcher.
        refresh "$manifest_url" || { error 'bootstrap failed; no launcher installed'; exit 1; }
        source_tmp=$(mktemp "$app_dir/.source.XXXXXXXX")
        printf '%s\n' "$manifest_url" > "$source_tmp"
        chmod 600 "$source_tmp"
        mv -f "$source_tmp" "$app_dir/source"
        launcher_tmp=$(mktemp "$bin_dir/.bdv.XXXXXXXX")
        cp "$0" "$launcher_tmp"
        chmod 700 "$launcher_tmp"
        mv -f "$launcher_tmp" "$bin_dir/bdv"
        printf 'Installed verified bdv in %s (launcher: %s/bdv).\n' "$app_dir" "$bin_dir"
        ;;
esac
