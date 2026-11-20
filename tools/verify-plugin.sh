#!/bin/bash
# Verify: 1) whether localPortNumber=0 works  2) the argument format for launching the plugin directly  3) end-to-end SSH + HostKeyAlias
set +e
D=/tmp/smp-test
PLUGIN=/usr/local/bin/session-manager-plugin
# The test environment is passed via environment variables, never committed
PROFILE=${SSMT_TEST_PROFILE:?set SSMT_TEST_PROFILE}
REGION=${SSMT_TEST_REGION:?set SSMT_TEST_REGION}
TARGET=${SSMT_TEST_INSTANCE:?set SSMT_TEST_INSTANCE (test instance ID)}
PROF="--profile $PROFILE --region $REGION"
rm -rf $D; mkdir -p $D/shim

redact() { sed -E 's/("[Tt]okenValue" *: *")[^"]*/\1<REDACTED>/g; s/(--?token[^ ]* +)[A-Za-z0-9+\/=._-]{20,}/\1<REDACTED>/g'; }

cleanup() {
  pkill -f "session-manager-plugin" 2>/dev/null
  for sid in $(aws ssm describe-sessions $PROF --state Active --query 'Sessions[].SessionId' --output text 2>/dev/null); do
    aws ssm terminate-session $PROF --session-id "$sid" >/dev/null 2>&1 && echo "  terminated $sid"
  done
}

echo "######## 1. AWS-StartPortForwardingSession parameter definitions"
aws ssm describe-document $PROF --name AWS-StartPortForwardingSession \
  --query 'Document.Parameters' --output json

echo
echo "######## 2. shim records argv without starting the plugin -- capture the arguments for a direct launch"
cat > $D/shim/session-manager-plugin <<'SHIM'
#!/bin/bash
n=0
for a in "$@"; do n=$((n+1)); printf '%s' "$a" > /tmp/smp-test/arg$n; done
echo "$n" > /tmp/smp-test/argc
exit 0
SHIM
chmod +x $D/shim/session-manager-plugin

PATH=$D/shim:$PATH aws ssm start-session $PROF --target $TARGET \
  --document-name AWS-StartPortForwardingSession \
  --parameters portNumber=22,localPortNumber=0 > $D/cli1.out 2>&1
echo "--- CLI exit code $?, output:"; cat $D/cli1.out | redact
ARGC=$(cat $D/argc 2>/dev/null || echo 0)
echo "--- plugin received $ARGC arguments:"
for i in $(seq 1 "$ARGC"); do
  printf '  argv[%s] (%s chars): ' "$i" "$(wc -c < $D/arg$i | tr -d ' ')"
  cut -c1-300 $D/arg$i | redact; echo
done

echo
echo "######## 3. launch the real plugin directly with these arguments (bypassing the aws CLI)"
ARGS=()
for i in $(seq 1 "$ARGC"); do ARGS+=("$(cat $D/arg$i)"); done
"$PLUGIN" "${ARGS[@]}" > $D/plugin.out 2>&1 &
PPID_=$!
for i in $(seq 1 30); do grep -qiE "port [0-9]+|Waiting for connections|opened for sessionId" $D/plugin.out 2>/dev/null && break; sleep 0.5; done
echo "--- plugin output:"; cat $D/plugin.out | redact
PORT=$(lsof -nP -iTCP -sTCP:LISTEN -a -p $PPID_ 2>/dev/null | awk 'NR>1{print $9}' | sed 's/.*://' | head -1)
echo "--- listeners seen by lsof:"
lsof -nP -iTCP -sTCP:LISTEN -a -p $PPID_ 2>/dev/null | sed 's/^/    /'
echo "--- parsed port: ${PORT:-not found}"

if [ -n "$PORT" ]; then
  echo
  echo "######## 4. end to end: push public key + ssh (check the HostKeyAlias prompt text)"
  ssh-keygen -q -t ed25519 -N '' -C smp-test -f $D/key
  aws ec2-instance-connect send-ssh-public-key $PROF --instance-id $TARGET \
    --instance-os-user ubuntu --ssh-public-key "file://$D/key.pub" \
    --query Success --output text
  echo "--- 4a. StrictHostKeyChecking=ask, empty known_hosts (check the prompt text)"
  ssh -o StrictHostKeyChecking=ask -o UserKnownHostsFile=$D/known_hosts \
      -o HostKeyAlias=$TARGET -o ConnectTimeout=10 -o BatchMode=yes \
      -p "$PORT" -i $D/key ubuntu@127.0.0.1 true </dev/null 2>&1 | sed 's/^/    /'
  echo "--- 4b. accept-new, real connection"
  ssh -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=$D/known_hosts \
      -o HostKeyAlias=$TARGET -o ConnectTimeout=10 \
      -p "$PORT" -i $D/key ubuntu@127.0.0.1 'echo CONNECTED; hostname; uptime' </dev/null 2>&1 | sed 's/^/    /'
  echo "--- 4c. resulting known_hosts content (which key it is recorded under)"
  sed -E 's/(AAAA[A-Za-z0-9+\/]{16})[A-Za-z0-9+\/=]+/\1.../' $D/known_hosts 2>/dev/null | sed 's/^/    /'
  echo "--- 4d. also connect via ::1 (check IPv6 loopback)"
  ssh -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=$D/known_hosts \
      -o HostKeyAlias=$TARGET -o ConnectTimeout=5 \
      -p "$PORT" -i $D/key ubuntu@::1 'echo IPV6_OK' </dev/null 2>&1 | tail -2 | sed 's/^/    /'
fi

echo
echo "######## 5. cleanup"
kill $PPID_ 2>/dev/null
cleanup
echo "--- remaining Active sessions:"
aws ssm describe-sessions $PROF --state Active --query 'Sessions[].[SessionId,Status]' --output text 2>&1 | sed 's/^/    /'
rm -f $D/arg* $D/argc $D/key $D/key.pub
echo "DONE"
