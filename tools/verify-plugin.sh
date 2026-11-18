#!/bin/bash
# 验证：1) localPortNumber=0 是否可用  2) 直接启动 plugin 的参数格式  3) 端到端 SSH + HostKeyAlias
set +e
D=/tmp/smp-test
PLUGIN=/usr/local/bin/session-manager-plugin
# 测试环境通过环境变量传入，不写进仓库
PROFILE=${SSMT_TEST_PROFILE:?需要设置 SSMT_TEST_PROFILE}
REGION=${SSMT_TEST_REGION:?需要设置 SSMT_TEST_REGION}
TARGET=${SSMT_TEST_INSTANCE:?需要设置 SSMT_TEST_INSTANCE（测试实例 ID）}
PROF="--profile $PROFILE --region $REGION"
rm -rf $D; mkdir -p $D/shim

redact() { sed -E 's/("[Tt]okenValue" *: *")[^"]*/\1<REDACTED>/g; s/(--?token[^ ]* +)[A-Za-z0-9+\/=._-]{20,}/\1<REDACTED>/g'; }

cleanup() {
  pkill -f "session-manager-plugin" 2>/dev/null
  for sid in $(aws ssm describe-sessions $PROF --state Active --query 'Sessions[].SessionId' --output text 2>/dev/null); do
    aws ssm terminate-session $PROF --session-id "$sid" >/dev/null 2>&1 && echo "  terminated $sid"
  done
}

echo "######## 1. AWS-StartPortForwardingSession 的参数定义"
aws ssm describe-document $PROF --name AWS-StartPortForwardingSession \
  --query 'Document.Parameters' --output json

echo
echo "######## 2. shim 只记录 argv 不启动 plugin —— 拿到直接启动所需的参数"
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
echo "--- CLI 退出码 $? ，输出："; cat $D/cli1.out | redact
ARGC=$(cat $D/argc 2>/dev/null || echo 0)
echo "--- plugin 收到 $ARGC 个参数："
for i in $(seq 1 "$ARGC"); do
  printf '  argv[%s] (%s 字符): ' "$i" "$(wc -c < $D/arg$i | tr -d ' ')"
  cut -c1-300 $D/arg$i | redact; echo
done

echo
echo "######## 3. 用这些参数直接启动真正的 plugin（不经过 aws CLI）"
ARGS=()
for i in $(seq 1 "$ARGC"); do ARGS+=("$(cat $D/arg$i)"); done
"$PLUGIN" "${ARGS[@]}" > $D/plugin.out 2>&1 &
PPID_=$!
for i in $(seq 1 30); do grep -qiE "port [0-9]+|Waiting for connections|opened for sessionId" $D/plugin.out 2>/dev/null && break; sleep 0.5; done
echo "--- plugin 输出："; cat $D/plugin.out | redact
PORT=$(lsof -nP -iTCP -sTCP:LISTEN -a -p $PPID_ 2>/dev/null | awk 'NR>1{print $9}' | sed 's/.*://' | head -1)
echo "--- lsof 看到的监听："
lsof -nP -iTCP -sTCP:LISTEN -a -p $PPID_ 2>/dev/null | sed 's/^/    /'
echo "--- 解析出的端口：${PORT:-未取到}"

if [ -n "$PORT" ]; then
  echo
  echo "######## 4. 端到端：推送公钥 + ssh（验证 HostKeyAlias 的提示文案）"
  ssh-keygen -q -t ed25519 -N '' -C smp-test -f $D/key
  aws ec2-instance-connect send-ssh-public-key $PROF --instance-id $TARGET \
    --instance-os-user ubuntu --ssh-public-key "file://$D/key.pub" \
    --query Success --output text
  echo "--- 4a. StrictHostKeyChecking=ask，known_hosts 为空（看提示文案）"
  ssh -o StrictHostKeyChecking=ask -o UserKnownHostsFile=$D/known_hosts \
      -o HostKeyAlias=$TARGET -o ConnectTimeout=10 -o BatchMode=yes \
      -p "$PORT" -i $D/key ubuntu@127.0.0.1 true </dev/null 2>&1 | sed 's/^/    /'
  echo "--- 4b. accept-new，实际连接"
  ssh -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=$D/known_hosts \
      -o HostKeyAlias=$TARGET -o ConnectTimeout=10 \
      -p "$PORT" -i $D/key ubuntu@127.0.0.1 'echo CONNECTED; hostname; uptime' </dev/null 2>&1 | sed 's/^/    /'
  echo "--- 4c. 生成的 known_hosts 内容（按什么键记录）"
  sed -E 's/(AAAA[A-Za-z0-9+\/]{16})[A-Za-z0-9+\/=]+/\1.../' $D/known_hosts 2>/dev/null | sed 's/^/    /'
  echo "--- 4d. 同时用 ::1 连接（验证 IPv6 回环）"
  ssh -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=$D/known_hosts \
      -o HostKeyAlias=$TARGET -o ConnectTimeout=5 \
      -p "$PORT" -i $D/key ubuntu@::1 'echo IPV6_OK' </dev/null 2>&1 | tail -2 | sed 's/^/    /'
fi

echo
echo "######## 5. 清理"
kill $PPID_ 2>/dev/null
cleanup
echo "--- 剩余 Active 会话："
aws ssm describe-sessions $PROF --state Active --query 'Sessions[].[SessionId,Status]' --output text 2>&1 | sed 's/^/    /'
rm -f $D/arg* $D/argc $D/key $D/key.pub
echo "DONE"
