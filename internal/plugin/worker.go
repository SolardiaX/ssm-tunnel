package plugin

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	// The plugin's own session code, compiled into ssmt (design doc 5.1). The blank imports register the
	// session types the way the plugin's main package does.
	"github.com/aws/session-manager-plugin/src/sessionmanagerplugin/session"
	_ "github.com/aws/session-manager-plugin/src/sessionmanagerplugin/session/portsession"
	_ "github.com/aws/session-manager-plugin/src/sessionmanagerplugin/session/shellsession"
)

// SourceVersion is the session-manager-plugin release whose source is compiled into ssmt: go.mod pins the commit
// of its tag. The source's own version constant is a placeholder, so the release number is kept here; the update
// workflow changes both together. It is what the self-check and About report.
const SourceVersion = "1.2.896.0"

// WorkerCommand is the hidden ssmt subcommand that runs one session with the built-in plugin code.
const WorkerCommand = "session-worker"

// maxWorkerInput bounds what the worker reads before the session starts.
const maxWorkerInput = 1 << 20

// workerInput is what the core writes to a worker's stdin: the same values the plugin takes as its 6 positional
// arguments, but through a pipe, so the token never appears on a command line (7.1).
type workerInput struct {
	Response json.RawMessage `json:"response"` // StartSession response; contains the token: never log it
	Region   string          `json:"region"`
	Profile  string          `json:"profile"`
	Request  json.RawMessage `json:"request"`
	Endpoint string          `json:"endpoint"`
}

func (s Spec) workerInput() ([]byte, error) {
	return json.Marshal(workerInput{Response: s.Response, Region: s.Region, Profile: s.Profile, Request: s.Request, Endpoint: s.Endpoint})
}

// readWorkerInput reads the one JSON value the core writes first. The returned reader is the rest of stdin.
func readWorkerInput(stdin io.Reader) (workerInput, io.Reader, error) {
	r := bufio.NewReader(stdin)
	dec := json.NewDecoder(io.LimitReader(r, maxWorkerInput))
	var in workerInput
	if err := dec.Decode(&in); err != nil {
		return in, nil, fmt.Errorf("%s is run by ssmt itself, with its input on stdin: %w", WorkerCommand, err)
	}
	if len(in.Response) == 0 || len(in.Request) == 0 || in.Region == "" {
		return in, nil, errors.New("incomplete worker input")
	}
	// The decoder may have buffered past the value; nothing else is ever written, so only EOF matters.
	return in, io.MultiReader(dec.Buffered(), r), nil
}

// lifeline returns when the owner's end of the pipe closes: the owning ssmt exited or was killed.
func lifeline(rest io.Reader) { io.Copy(io.Discard, rest) }

// RunWorker is `ssmt session-worker`: it reads one workerInput from stdin and runs the session with the plugin's
// own entry point, building the argument list in memory. The rest of stdin is a lifeline: the owning ssmt keeps
// the pipe open, and when it ends the worker exits too, so no orphan keeps a session alive (4.5). It returns only
// on bad input or when the session ends.
func RunWorker(stdin io.Reader, stdout io.Writer) error {
	in, rest, err := readWorkerInput(stdin)
	if err != nil {
		return err
	}
	go func() {
		lifeline(rest)
		os.Exit(0)
	}()
	args := []string{Binary, string(in.Response), in.Region, "StartSession", in.Profile, string(in.Request), in.Endpoint}
	session.ValidateInputAndStartSession(args, stdout)
	return nil
}
