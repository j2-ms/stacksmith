# SPDX-License-Identifier: Apache-2.0
# The pinned --start launcher runs the verified ./install.sh from its private
# work directory, then publishes the binary from its reserved staging path.
# It predates a separate callback for installing recovery. Match BOTH paths
# and the command, never an ordinary verification or updater download.
# A signed installer can itself run --start. It keeps a private $work
# directory while launching the selected installer, then sets mode=install.
# Only that child decides whether its release includes a recovery tool.
if [[ $mode == install && -z $work ]] ||
   [[ $mode == download && $all == false && $EUID == 0 && $0 == ./install.sh &&
      $directory =~ ^/usr/local/bin/\.stacksmith-install\.[a-zA-Z0-9]{8}/assets$ &&
      ${OLDPWD:-} =~ ^/root/stacksmith\.[a-zA-Z0-9]{8}$ ]]; then
  if [[ $mode == download ]]; then
    if [[ $PWD != "$directory" || ! -f $OLDPWD/install.sh.sigstore.json ]] ||
       ! trusted "$OLDPWD" 06077 || ! trusted "${directory%/*}" 06077 || ! trusted "$directory" 06077; then
      die 'unsafe recovery staging directory'
    fi
  fi
  (
    set -C
    cat > ./stacksmith-recover <<'STACKSMITH_RECOVERY'
# EMBED RECOVERY
STACKSMITH_RECOVERY
    /bin/bash -p ./stacksmith-recover --install
  )
  # The helper passed its self-test. The CLI has yet to be published and
  # a fresh installation has no update record to check.
  printf 'Offline recovery tool verified\n/usr/local/bin/stacksmith-recover\n'
elif [[ $mode == verify || $mode == download ]]; then
  if $all; then
    printf 'Verified all signed assets for Stacksmith %s.\n' "$tag"
  else
    printf 'Verified Stacksmith %s for Linux amd64 and arm64.\n' "$tag"
  fi
  printf 'Source commit\n%s\n' "$commit"
fi
