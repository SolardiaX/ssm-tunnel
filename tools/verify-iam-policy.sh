#!/bin/bash
# 用一个只挂第 6 节最小权限策略的临时角色，实测这份策略够不够用
set +e
D=/tmp/iam-test; rm -rf $D; mkdir -p $D
# 测试环境通过环境变量传入，不写进仓库
PROFILE=${SSMT_TEST_PROFILE:?需要设置 SSMT_TEST_PROFILE（有 IAM 管理权限的 profile）}
ACC=${SSMT_TEST_ACCOUNT:?需要设置 SSMT_TEST_ACCOUNT（12 位账号 ID）}
REGION=${SSMT_TEST_REGION:?需要设置 SSMT_TEST_REGION}
TARGET=${SSMT_TEST_INSTANCE:?需要设置 SSMT_TEST_INSTANCE（测试实例 ID）}
P="--profile $PROFILE"
R="--region $REGION"
ROLE=ssm-tunnel-minperm-test
PLUGIN=/usr/local/bin/session-manager-plugin
redact(){ sed -E 's/("[Tt]okenValue" *: *")[^"]*/\1<REDACTED>/g; s/(ASIA|aws_secret|SessionToken)[A-Za-z0-9+\/=]{8,}/\1<REDACTED>/g'; }

echo "######## 0. 前置检查"
aws ssm describe-instance-information $P --region $REGION \
  --filters Key=InstanceIds,Values=$TARGET \
  --query 'InstanceInformationList[].[PingStatus,PlatformName,AgentVersion]' --output text

cat > $D/trust.json <<EOF
{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":"arn:aws:iam::$ACC:root"},"Action":"sts:AssumeRole"}]}
EOF
cat > $D/policy.json <<EOF
{
  "Version": "2012-10-17",
  "Statement": [
    { "Sid":"Instances","Effect":"Allow","Action":"ssm:StartSession",
      "Resource":"arn:aws:ec2:*:$ACC:instance/$TARGET" },
    { "Sid":"Documents","Effect":"Allow","Action":"ssm:StartSession",
      "Resource":"arn:aws:ssm:*::document/AWS-StartPortForwardingSession" },
    { "Sid":"OwnSessions","Effect":"Allow",
      "Action":["ssm:TerminateSession","ssm:ResumeSession","ssmmessages:OpenDataChannel"],
      "Resource":"arn:aws:ssm:*:*:session/*",
      "Condition":{"StringEquals":{"ssm:resourceTag/aws:ssmmessages:session-id":"\${aws:userid}"}} },
    { "Sid":"Discovery","Effect":"Allow",
      "Action":["ssm:DescribeInstanceInformation","ec2:DescribeInstances","ec2:DescribeRegions"],"Resource":"*" },
    { "Sid":"PushSshKey","Effect":"Allow","Action":"ec2-instance-connect:SendSSHPublicKey",
      "Resource":"arn:aws:ec2:*:$ACC:instance/*",
      "Condition":{"StringEquals":{"ec2:osuser":["ubuntu","ec2-user"]}} }
  ]
}
EOF
echo "--- 将要创建的内联策略（实例用显式 ARN，不依赖标签）："; cat $D/policy.json

echo
echo "######## 1. 创建临时角色"
aws iam create-role $P --role-name $ROLE --assume-role-policy-document file://$D/trust.json \
  --description "temp role to verify ssm-tunnel minimal IAM policy; delete after test" \
  --query 'Role.Arn' --output text
aws iam put-role-policy $P --role-name $ROLE --policy-name minperm --policy-document file://$D/policy.json \
  && echo "  内联策略已附加"
echo "  等待 IAM 生效…"; sleep 12

echo
echo "######## 2. assume 这个角色"
CREDS=$(aws sts assume-role $P --role-arn arn:aws:iam::$ACC:role/$ROLE \
  --role-session-name minperm-test --duration-seconds 3600 \
  --query 'Credentials.[AccessKeyId,SecretAccessKey,SessionToken]' --output text)
if [ -z "$CREDS" ]; then echo "  assume 失败，中止"; else
export AWS_ACCESS_KEY_ID=$(echo "$CREDS" | cut -f1)
export AWS_SECRET_ACCESS_KEY=$(echo "$CREDS" | cut -f2)
export AWS_SESSION_TOKEN=$(echo "$CREDS" | cut -f3)
export AWS_DEFAULT_REGION=$REGION
unset AWS_PROFILE
echo "--- 生效 region: $(aws configure get region 2>/dev/null) / AWS_DEFAULT_REGION=$AWS_DEFAULT_REGION"
echo "--- 现在的身份（应为 assumed-role/$ROLE）："
aws sts get-caller-identity --query '[Arn,UserId]' --output text
USERID=$(aws sts get-caller-identity --query UserId --output text)

echo
echo "######## 3. 正向测试（都应该成功）"
t(){ printf '  %-46s ' "$1"; shift; out=$("$@" 2>&1); if [ $? -eq 0 ]; then echo "✅ $(echo "$out"|tr '\n' ' '|cut -c1-70)"; else echo "❌ $(echo "$out"|grep -oE '\(.*\)|AccessDenied.*'|head -1|cut -c1-110)"; fi; }
t "sts:GetCallerIdentity（策略里没写，应仍可用）" aws sts get-caller-identity --query Account --output text
t "ssm:DescribeInstanceInformation" aws ssm describe-instance-information $R --query 'length(InstanceInformationList)' --output text
t "ec2:DescribeInstances" aws ec2 describe-instances $R --instance-ids $TARGET --query 'Reservations[0].Instances[0].InstanceId' --output text
t "ec2:DescribeRegions" aws ec2 describe-regions $R --query 'length(Regions)' --output text
ssh-keygen -q -t ed25519 -N '' -C iam-test -f $D/key
t "ec2-instance-connect:SendSSHPublicKey (ubuntu)" aws ec2-instance-connect send-ssh-public-key $R --instance-id $TARGET --instance-os-user ubuntu --ssh-public-key "file://$D/key.pub" --query Success --output text

echo
echo "######## 4. 建隧道 + 实际转发（验证 ssmmessages:OpenDataChannel）"
aws ssm start-session $R --target $TARGET \
  --document-name AWS-StartPortForwardingSession \
  --parameters portNumber=22,localPortNumber=0 > $D/sess.out 2>&1 &
SPID=$!
for i in $(seq 1 40); do grep -qE "Port [0-9]+ opened|rror|denied" $D/sess.out 2>/dev/null && break; sleep 0.5; done
echo "--- start-session 输出："; cat $D/sess.out | redact | sed 's/^/    /'
PORT=$(grep -oE "Port [0-9]+ opened" $D/sess.out | grep -oE "[0-9]+")
SID=$(grep -oE "SessionId: [A-Za-z0-9_.-]+" $D/sess.out | awk '{print $2}')
echo "--- 端口=${PORT:-无}  会话ID=${SID:-无}"

if [ -n "$PORT" ]; then
  aws ec2-instance-connect send-ssh-public-key $R --instance-id $TARGET --instance-os-user ubuntu --ssh-public-key "file://$D/key.pub" >/dev/null 2>&1
  printf '  %-46s ' "通过隧道实际 ssh（证明数据通道可用）"
  if ssh -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=$D/kh -o HostKeyAlias=$TARGET \
     -o ConnectTimeout=15 -p "$PORT" -i $D/key ubuntu@127.0.0.1 'echo DATA_CHANNEL_OK' </dev/null 2>$D/ssh.err | grep -q DATA_CHANNEL_OK; then
    echo "✅ 数据通道打通，ssmmessages:OpenDataChannel 足够"
  else
    echo "❌ 失败：$(tail -2 $D/ssh.err | tr '\n' ' ' | cut -c1-140)"
  fi
fi

echo
echo "######## 5. 反向测试（都应该被拒绝，证明限制生效）"
n(){ printf '  %-46s ' "$1"; shift; out=$("$@" 2>&1); if [ $? -ne 0 ]; then echo "✅ 已拒绝：$(echo "$out"|grep -oE 'AccessDenied[A-Za-z]*|not authorized[^.]*'|head -1|cut -c1-60)"; else echo "⚠️ 竟然成功了：$(echo "$out"|tr '\n' ' '|cut -c1-60)"; fi; }
n "StartSession 用未授权的文档 AWS-StartSSHSession" aws ssm start-session $R --target $TARGET --document-name AWS-StartSSHSession --parameters portNumber=22
n "SendSSHPublicKey 用 osuser=root" aws ec2-instance-connect send-ssh-public-key $R --instance-id $TARGET --instance-os-user root --ssh-public-key "file://$D/key.pub"
n "ssm:DescribeSessions（策略里没有）" aws ssm describe-sessions $R --state Active
n "ec2:StopInstances（策略里没有）" aws ec2 stop-instances $R --instance-ids $TARGET --dry-run

echo
echo "######## 6. TerminateSession —— 验证 session-id 条件对 assumed-role 成不成立"
echo "    aws:userid = $USERID"
if [ -n "$SID" ]; then
  echo "    会话ID    = $SID"
  printf '  %-46s ' "ssm:TerminateSession（带 session-id 条件）"
  out=$(aws ssm terminate-session $R --session-id "$SID" 2>&1)
  if [ $? -eq 0 ]; then echo "✅ 成功，条件写法正确"; else echo "❌ $(echo "$out"|grep -oE 'AccessDenied.*'|cut -c1-150)"; fi
fi
kill $SPID 2>/dev/null; pkill -f session-manager-plugin 2>/dev/null
unset AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN AWS_DEFAULT_REGION
fi

echo
echo "######## 7. 清理"
if [ -n "$SID" ]; then aws ssm terminate-session $P --region $REGION --session-id "$SID" >/dev/null 2>&1 && echo "  已用 admin 兜底结束会话 $SID"; fi
aws iam delete-role-policy $P --role-name $ROLE --policy-name minperm && echo "  已删内联策略"
aws iam delete-role $P --role-name $ROLE && echo "  已删角色 $ROLE"
echo "--- 确认角色已不存在："
aws iam get-role $P --role-name $ROLE --query 'Role.Arn' --output text 2>&1 | tail -1
rm -rf $D
echo "DONE"
