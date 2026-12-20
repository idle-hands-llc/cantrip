#!/usr/bin/env bash
# Creates the self-signed "Cantrip Local Dev" code-signing certificate in the login keychain.
# bundle.sh signs Cantrip.app with it, so macOS keeps Cantrip's Accessibility and Microphone
# grants across rebuilds instead of tying them to one build's hash.
SIGNING_NAME='Cantrip Local Dev'
SIGNING_KEYCHAIN="$HOME/Library/Keychains/login.keychain-db"

mac_signing_identity() {
  local identities fingerprint
  # Do not use -v: the self-signed certificate isn't trusted. Return the exact
  # fingerprint, so codesign never chooses among names or search-list keychains.
  identities=$(security find-identity -p codesigning "$SIGNING_KEYCHAIN") || return 1
  fingerprint=$(awk -F '"' -v name="$SIGNING_NAME" '$2 == name {
    if (NF < 3 || split($1, fields, " ") < 2) exit 1
    if (!seen[fields[2]]++) print fields[2]
  }' <<<"$identities") || return 1
  if [[ -n $fingerprint && ! $fingerprint =~ ^[[:xdigit:]]{40}$ ]]; then
    echo "[cantrip] cannot select one \"$SIGNING_NAME\" identity; inspect the login keychain in Keychain Access" >&2
    return 1
  fi
  printf '%s\n' "$fingerprint"
}

make_signing_cert() {
  local identity certificates answer pass
  # Use Apple's LibreSSL to write the PKCS#12 encryption that security import reads.
  local openssl=/usr/bin/openssl
  identity=$(mac_signing_identity)
  if [[ -n $identity ]]; then
    echo "[cantrip] \"$SIGNING_NAME\" is already in the login keychain"
    return 0
  fi
  if certificates=$(security find-certificate -a "$SIGNING_KEYCHAIN" 2>&1); then
    :
  elif [[ $? != 44 ]]; then # errSecItemNotFound (-25300) in an empty login keychain
    printf '%s\n' "$certificates" >&2
    echo '[cantrip] could not inspect certificates in the login keychain; unlock or inspect it before retrying' >&2
    return 1
  fi
  if grep -Fq "\"alis\"<blob>=\"$SIGNING_NAME\"" <<<"$certificates"; then
    echo "[cantrip] a \"$SIGNING_NAME\" certificate exists without a usable private key. Restore its key or inspect it in Keychain Access; no changes were made." >&2
    return 1
  fi

  printf '%s\n' \
    "Cantrip can create a self-signed code-signing identity, \"$SIGNING_NAME\", in your login keychain." \
    'It lets this checkout sign rebuilds consistently; codesign will be allowed to use the new private key.' \
    'This adds no system trust, grants no Microphone or Accessibility permissions, and is not Developer ID or notarization. No paid Apple account is needed.' >&2
  printf 'Type yes to add this identity (anything else cancels): ' >&2
  if ! IFS= read -r answer || [[ $answer != yes ]]; then
    echo '[cantrip] no signing identity created; rerun make setup when ready' >&2
    return 1
  fi

  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  pass="$("$openssl" rand -hex 16)"

  cat > "$tmp/cert.cnf" <<CNF
[req]
distinguished_name = dn
x509_extensions = ext
prompt = no
[dn]
CN = $SIGNING_NAME
[ext]
basicConstraints = critical, CA:false
keyUsage = critical, digitalSignature
extendedKeyUsage = critical, codeSigning
CNF

  "$openssl" req -x509 -newkey rsa:2048 -nodes -days 3650 -config "$tmp/cert.cnf" \
    -keyout "$tmp/key.pem" -out "$tmp/cert.pem"
  "$openssl" pkcs12 -export -inkey "$tmp/key.pem" -in "$tmp/cert.pem" -name "$SIGNING_NAME" \
    -passout "pass:$pass" -out "$tmp/identity.p12"
  security import "$tmp/identity.p12" -k "$SIGNING_KEYCHAIN" -P "$pass" -T /usr/bin/codesign

  echo "[cantrip] created \"$SIGNING_NAME\" in the login keychain"
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
  set -euo pipefail
  make_signing_cert
fi
