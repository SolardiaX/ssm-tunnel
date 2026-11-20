package rdp

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/plugin"
	"ssm-tunnel/internal/session"
)

// CommandDocument is the session document used for provisioning. Using ssm:StartSession (which tunnels need
// anyway) instead of Run Command keeps the IAM surface smaller, and session I/O stays out of command history
// (4.11).
const CommandDocument = "AWS-StartNonInteractiveCommand"

// CommandTimeout is the time budget of one provisioning session.
const CommandTimeout = 90 * time.Second

// Runner runs a PowerShell script on the instance and returns its stdout.
type Runner func(ctx context.Context, script string) (string, error)

// SessionRunner runs commands via StartSession + plugin. **Not yet verified on a real Windows instance** (section 10).
func SessionRunner(api session.API, pluginPath, profile, region, target, tunnelName string) Runner {
	return func(ctx context.Context, script string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, CommandTimeout)
		defer cancel()
		params := map[string][]string{"command": {script}}
		out, err := api.StartSession(ctx, &ssm.StartSessionInput{
			Target:       aws.String(target),
			DocumentName: aws.String(CommandDocument),
			Parameters:   params,
			Reason:       aws.String(session.Reason(tunnelName) + "/rdp"),
		})
		if err != nil {
			return "", err
		}
		id := aws.ToString(out.SessionId)
		defer func() {
			tctx, c := context.WithTimeout(context.Background(), session.CallTimeout)
			defer c()
			session.Terminator(api)(tctx, id)
		}()
		resp, _ := json.Marshal(map[string]string{
			"SessionId": id, "TokenValue": aws.ToString(out.TokenValue), "StreamUrl": aws.ToString(out.StreamUrl),
		})
		req, _ := json.Marshal(map[string]any{"Target": target, "DocumentName": CommandDocument, "Parameters": params})
		return plugin.RunOnce(ctx, plugin.Spec{Path: pluginPath, Response: resp, Region: region, Profile: profile,
			Request: req, Endpoint: session.Endpoint(region)})
	}
}

// Provision sets a new random password for user and returns the plaintext. The plaintext lives only in core
// memory; the private key is discarded after use and never written to disk (4.11).
func Provision(ctx context.Context, run Runner, user string, groups []string) (string, error) {
	kp, err := NewKeyPair()
	if err != nil {
		return "", err
	}
	defer kp.Forget()
	script, err := ProvisionScript(user, groups, kp.PublicXML())
	if err != nil {
		return "", err
	}
	out, err := run(ctx, script)
	if err != nil {
		return "", err
	}
	ct, err := ParseOutput(out)
	if err != nil {
		return "", err
	}
	return kp.Decrypt(ct)
}

// Scramble resets the password to a random value and discards it: the returned ciphertext is dropped without
// decrypting, so the password just shown is invalidated immediately (4.11 step 5).
func Scramble(ctx context.Context, run Runner, user string, groups []string) error {
	kp, err := NewKeyPair()
	if err != nil {
		return err
	}
	xml := kp.PublicXML()
	kp.Forget() // drop the private key first: nobody can decrypt the returned ciphertext
	script, err := ProvisionScript(user, groups, xml)
	if err != nil {
		return err
	}
	out, err := run(ctx, script)
	if err != nil {
		return err
	}
	if _, err := ParseOutput(out); err != nil {
		return errors.New("instance did not confirm the password change")
	}
	return nil
}

// List lists the ssmt- accounts on the instance.
func List(ctx context.Context, run Runner) ([]string, error) {
	out, err := run(ctx, ListScript())
	if err != nil {
		return nil, err
	}
	return ParseList(out), nil
}

// Delete deletes the given ssmt- accounts and returns those actually deleted.
func Delete(ctx context.Context, run Runner, users []string) ([]string, error) {
	script, err := DeleteScript(users)
	if err != nil {
		return nil, err
	}
	out, err := run(ctx, script)
	if err != nil {
		return nil, err
	}
	return ParseList(out), nil
}
