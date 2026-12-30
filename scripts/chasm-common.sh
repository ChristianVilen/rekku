# The steps that scripts/chasm-bridge and scripts/chasm-sync share. They source
# this file. The steps run in the current directory, which must be a clone of
# the fork with the release tags and the upstream/main of raine/chasm.

die() {
    printf '%s\n' "$@" >&2
    exit 1
}

out=""
err=""
staged=""
attributes=""
remove_temp_files() {
    local file
    for file in "$out" "$err" "$staged" "$attributes"; do
        [ -z "$file" ] || rm -f "$file"
    done
}
trap remove_temp_files EXIT

# Sets version and tag.
read_installed_version() {
    local installed output
    installed="${CHASM_INSTALLED:-$(command -v chasm || true)}"
    [ -n "$installed" ] && [ -x "$installed" ] ||
        die "No installed chasm command found." \
            "Install Chasm from https://github.com/raine/chasm." \
            "If the command is not on your PATH, set CHASM_INSTALLED to its path."
    output="$("$installed" --version)" || die "$installed --version failed."
    [[ "$output" =~ ^chasm\ ([0-9]+\.[0-9]+\.[0-9]+)(\+.+)?$ ]] ||
        die "Unexpected output from $installed --version: $output"
    version="${BASH_REMATCH[1]}"
    tag="v$version"
}

# Rebases the fork's own commits, up to HEAD, onto $tag. If that fails, it
# restores HEAD, sets conflicts to the conflicting files, and returns 1.
rebase_onto_tag() {
    local tag_commit base rebased=yes
    tag_commit="$(git rev-parse -q --verify "refs/tags/$tag^{commit}")" ||
        die "Upstream has no tag $tag. The installed bridge is kept."
    base="$(git merge-base HEAD upstream/main)" ||
        die "The fork and upstream have no common commit."
    [ "$base" != "$tag_commit" ] || return 0

    # Each release changes the same place in the changelog as the fork's commit.
    # "union" keeps the lines of both sides.
    attributes="$(mktemp)"
    echo 'CHANGELOG.md merge=union' >"$attributes"
    git -c core.attributesFile="$attributes" rebase --onto "$tag" "$base" || rebased=no
    rm -f "$attributes"
    attributes=""
    [ "$rebased" = no ] || return 0

    conflicts="$(git diff --name-only --diff-filter=U)"
    if [ -d "$(git rev-parse --git-path rebase-merge)" ]; then
        git rebase --abort
    fi
    return 1
}

# Inside Chasm these point at the live channel.
unset_chasm_variables() {
    local name
    for name in $(compgen -v CHASM_); do
        unset "$name"
    done
}

build_and_test_bridge() {
    cargo build --locked -p chasm -p chasm-daemon -p chasm-shim &&
        cargo test --locked -p chasm --test ctl_bridge
}

# Checks the built bridge against the running Chasm, then installs it. To check
# it against another Chasm than the live one, set REKKU_CHASM_CHANNEL.
check_and_install_bridge() {
    local built="${CARGO_TARGET_DIR:-target}/debug/chasm"
    out="$(mktemp)"
    err="$(mktemp)"
    # The bridge ends when stdin closes. No commands are sent, so this only reads.
    sleep 3 | CHASM_CHANNEL="${REKKU_CHASM_CHANNEL:-stable}" "$built" ctl bridge >"$out" 2>"$err" || true
    if ! grep -q '^{"Welcome":' "$out"; then
        cat "$err" >&2
        die "The new bridge got no Welcome from the running Chasm. The installed bridge is kept." \
            "Make sure that Chasm $version is open, then run this command again."
    fi

    local bin_dir="${REKKU_STATE_DIR:-$HOME/Library/Application Support/Rekku}/bin"
    mkdir -p "$bin_dir"
    staged="$(mktemp "$bin_dir/.chasm.XXXXXX")"
    cp "$built" "$staged"
    chmod 755 "$staged"
    mv -f "$staged" "$bin_dir/chasm"
    staged=""

    echo "Installed the bridge for Chasm $version."
    echo "Path: $bin_dir/chasm"
}
