# SPDX-License-Identifier: Apache-2.0
# The pinned --start launcher runs the verified ./install.sh from its private
# work directory, then publishes the binary from its reserved staging path.
# It predates a separate callback for installing recovery. Match BOTH paths
# and the command, never an ordinary verification or updater download.
if [[ $mode == install ]] ||
   [[ $mode == download && $all == false && $EUID == 0 && $0 == ./install.sh &&
      $directory =~ ^/usr/local/bin/\.stacksmith-install\.[a-zA-Z0-9]{8}/assets$ &&
      ${OLDPWD:-} =~ ^/root/stacksmith\.[a-zA-Z0-9]{8}$ ]]; then
  if [[ $mode == download ]]; then
    if [[ $PWD != "$directory" || ! -f $OLDPWD/install.sh.sigstore.json ]] ||
       ! trusted "$OLDPWD" 06077 || ! trusted "${directory%/*}" 06077 || ! trusted "$directory" 06077; then
      die 'unsafe recovery staging directory'
    fi
  fi
  phase 'Preparing offline CLI recovery'
  (
    set -C
    cat > ./stacksmith-recover <<'STACKSMITH_RECOVERY'
# EMBED RECOVERY
STACKSMITH_RECOVERY
    /bin/bash -p ./stacksmith-recover --install
  )
  printf 'Offline check after an update, even if Stacksmith cannot start\nsudo stacksmith-recover\n'
fi
