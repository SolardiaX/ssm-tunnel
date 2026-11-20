#!/bin/bash
# Use a temporary role with only the section 6 least-privilege policy attached to test whether the policy is sufficient
set +e
D=/tmp/iam-test; rm -rf $D; mkdir -p $D
# The test environment is passed via environment variables, never committed
PROFILE=${SSMT_TEST_PROFILE:?set SSMT_TEST_PROFILE (a profile with IAM admin permissions)}
ACC=${SSMT_TEST_ACCOUNT:?set SSMT_TEST_ACCOUNT (12-digit account ID)}
REGION=${SSMT_TEST_REGION:?set SSMT_TEST_REGION}
TARGET=${SSMT_TEST_INSTANCE:?set SSMT_TEST_INSTANCE (test instance ID)}
P="--profile $PROFILE"
R="--region $REGION"
ROLE=ssm-tunnel-minperm-test
PLUGIN=/usr/local/bin/session-manager-plugin
redact(){ sed -E 's/("[Tt]okenValue" *: *")[^"]*/\1<REDACTED>/g; s/(ASIA|aws_secret|SessionToken)[A-Za-z0-9+\/=]{8,}/\1<REDACTED>/g'; }

echo "######## 0. preflight"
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
echo "--- inline policy to be created (explicit instance ARN, no tag dependency):"; cat $D/policy.json

echo
echo "######## 1. create temporary role"
aws iam create-role $P --role-name $ROLE --assume-role-policy-document file://$D/trust.json \
  --description "temp role to verify ssm-tunnel minimal IAM policy; delete after test" \
  --query 'Role.Arn' --output text
aws iam put-role-policy $P --role-name $ROLE --policy-name minperm --policy-document file://$D/policy.json \
  && echo "  inline policy attached"
echo "  waiting for IAM to propagate..."; sleep 12

echo
echo "######## 2. assume the role"
CREDS=$(aws sts assume-role $P --role-arn arn:aws:iam::$ACC:role/$ROLE \
  --role-session-name minperm-test --duration-seconds 3600 \
  --query 'Credentials.[AccessKeyId,SecretAccessKey,SessionToken]' --output text)
if [ -z "$CREDS" ]; then echo "  assume failed, aborting"; else
export AWS_ACCESS_KEY_ID=$(echo "$CREDS" | cut -f1)
export AWS_SECRET_ACCESS_KEY=$(echo "$CREDS" | cut -f2)
export AWS_SESSION_TOKEN=$(echo "$CREDS" | cut -f3)
export AWS_DEFAULT_REGION=$REGION
unset AWS_PROFILE
echo "--- effective region: $(aws configure get region 2>/dev/null) / AWS_DEFAULT_REGION=$AWS_DEFAULT_REGION"
echo "--- current identity (should be assumed-role/$ROLE):"
aws sts get-caller-identity --query '[Arn,UserId]' --output text
USERID=$(aws sts get-caller-identity --query UserId --output text)

echo
echo "######## 3. positive tests (all should succeed)"
t(){ printf '  %-46s ' "$1"; shift; out=$("$@" 2>&1); if [ $? -eq 0 ]; then echo "✅ $(echo "$out"|tr '\n' ' '|cut -c1-70)"; else echo "❌ $(echo "$out"|grep -oE '\(.*\)|AccessDenied.*'|head -1|cut -c1-110)"; fi; }
t "sts:GetCallerIdentity (not in policy, should still work)" aws sts get-caller-identity --query Account --output text
t "ssm:DescribeInstanceInformation" aws ssm describe-instance-information $R --query 'length(InstanceInformationList)' --output text
t "ec2:DescribeInstances" aws ec2 describe-instances $R --instance-ids $TARGET --query 'Reservations[0].Instances[0].InstanceId' --output text
t "ec2:DescribeRegions" aws ec2 describe-regions $R --query 'length(Regions)' --output text
ssh-keygen -q -t ed25519 -N '' -C iam-test -f $D/key
t "ec2-instance-connect:SendSSHPublicKey (ubuntu)" aws ec2-instance-connect send-ssh-public-key $R --instance-id $TARGET --instance-os-user ubuntu --ssh-public-key "file://$D/key.pub" --query Success --output text

echo
echo "######## 4. open tunnel + real forwarding (verify ssmmessages:OpenDataChannel)"
aws ssm start-session $R --target $TARGET \
  --document-name AWS-StartPortForwardingSession \
  --parameters portNumber=22,localPortNumber=0 > $D/sess.out 2>&1 &
SPID=$!
for i in $(seq 1 40); do grep -qE "Port [0-9]+ opened|rror|denied" $D/sess.out 2>/dev/null && break; sleep 0.5; done
echo "--- start-session output:"; cat $D/sess.out | redact | sed 's/^/    /'
PORT=$(grep -oE "Port [0-9]+ opened" $D/sess.out | grep -oE "[0-9]+")
SID=$(grep -oE "SessionId: [A-Za-z0-9_.-]+" $D/sess.out | awk '{print $2}')
echo "--- port=${PORT:-none}  session ID=${SID:-none}"

if [ -n "$PORT" ]; then
  aws ec2-instance-connect send-ssh-public-key $R --instance-id $TARGET --instance-os-user ubuntu --ssh-public-key "file://$D/key.pub" >/dev/null 2>&1
  printf '  %-46s ' "real ssh through the tunnel (proves the data channel)"
  if ssh -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=$D/kh -o HostKeyAlias=$TARGET \
     -o ConnectTimeout=15 -p "$PORT" -i $D/key ubuntu@127.0.0.1 'echo DATA_CHANNEL_OK' </dev/null 2>$D/ssh.err | grep -q DATA_CHANNEL_OK; then
    echo "✅ data channel works, ssmmessages:OpenDataChannel is sufficient"
  else
    echo "❌ failed: $(tail -2 $D/ssh.err | tr '\n' ' ' | cut -c1-140)"
  fi
fi

echo
echo "######## 5. negative tests (all should be denied, proving the restrictions work)"
n(){ printf '  %-46s ' "$1"; shift; out=$("$@" 2>&1); if [ $? -ne 0 ]; then echo "✅ denied: $(echo "$out"|grep -oE 'AccessDenied[A-Za-z]*|not authorized[^.]*'|head -1|cut -c1-60)"; else echo "⚠️ unexpectedly succeeded: $(echo "$out"|tr '\n' ' '|cut -c1-60)"; fi; }
n "StartSession with unauthorized document AWS-StartSSHSession" aws ssm start-session $R --target $TARGET --document-name AWS-StartSSHSession --parameters portNumber=22
n "SendSSHPublicKey with osuser=root" aws ec2-instance-connect send-ssh-public-key $R --instance-id $TARGET --instance-os-user root --ssh-public-key "file://$D/key.pub"
n "ssm:DescribeSessions (not in policy)" aws ssm describe-sessions $R --state Active
n "ec2:StopInstances (not in policy)" aws ec2 stop-instances $R --instance-ids $TARGET --dry-run

echo
echo "######## 6. TerminateSession -- check whether the session-id condition holds for an assumed role"
echo "    aws:userid = $USERID"
if [ -n "$SID" ]; then
  echo "    session ID = $SID"
  printf '  %-46s ' "ssm:TerminateSession (with session-id condition)"
  out=$(aws ssm terminate-session $R --session-id "$SID" 2>&1)
  if [ $? -eq 0 ]; then echo "✅ succeeded, the condition is written correctly"; else echo "❌ $(echo "$out"|grep -oE 'AccessDenied.*'|cut -c1-150)"; fi
fi
kill $SPID 2>/dev/null; pkill -f session-manager-plugin 2>/dev/null
unset AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN AWS_DEFAULT_REGION
fi

echo
echo "######## 7. cleanup"
if [ -n "$SID" ]; then aws ssm terminate-session $P --region $REGION --session-id "$SID" >/dev/null 2>&1 && echo "  terminated session $SID with the admin profile as a fallback"; fi
aws iam delete-role-policy $P --role-name $ROLE --policy-name minperm && echo "  inline policy deleted"
aws iam delete-role $P --role-name $ROLE && echo "  role $ROLE deleted"
echo "--- confirm the role no longer exists:"
aws iam get-role $P --role-name $ROLE --query 'Role.Arn' --output text 2>&1 | tail -1
rm -rf $D
echo "DONE"
