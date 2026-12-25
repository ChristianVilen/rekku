// Command rekku is the Rekku server and the CLI that controls it.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"rekku/internal/control"
)

const usage = `Usage: rekku <command> [arguments]

Commands:
  serve [-v] [-debug] [-chasm-bridge <path>] [-chasm-channel <name>]
        [-log-file <path>]
                    Run the server. -v shows the tsnet logs. -debug shows
                    debug logs. -chasm-bridge is the chasm binary with the
                    bridge (default: bin/chasm in the state directory).
                    -chasm-channel is the Chasm channel (default: stable).
                    -log-file sends the log to a file. The path "default" is
                    ~/Library/Logs/Rekku/server.log.
  pair              Show a QR code that pairs a new device.
  devices           List the paired devices.
  devices rm <id>   Remove a paired device.
  status            Show the server status.
  awake [dur|off]   Show keep-awake status, set a manual timer (e.g. 2h),
                    or cancel the manual timer with off.
  version           Show the version.

The state is in ~/Library/Application Support/Rekku, or in $REKKU_STATE_DIR.
`

// errUsage means that the command line is wrong. The usage is already
// printed.
var errUsage = errors.New("usage")

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(1)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "serve":
		err = serve(args)
	case "pair":
		err = pairCommand(args)
	case "devices":
		err = devicesCommand(args)
	case "status":
		err = statusCommand(args)
	case "awake":
		err = awakeCommand(args)
	case "version":
		err = versionCommand(args)
	case "help", "-h", "-help", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "rekku: unknown command %q\n\n%s", cmd, usage)
		os.Exit(1)
	}
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		report(err)
		os.Exit(1)
	}
}

func report(err error) {
	var reply *control.ReplyError
	switch {
	case errors.Is(err, errUsage):
	case errors.Is(err, control.ErrNotRunning):
		fmt.Fprintln(os.Stderr, "The rekku server is not running. Start it with: rekku serve")
	case errors.As(err, &reply):
		fmt.Fprintln(os.Stderr, reply.Message)
	default:
		fmt.Fprintln(os.Stderr, "rekku:", err)
	}
}

// parseFlags parses the flags of a command and checks the number of the
// other arguments.
func parseFlags(fs *flag.FlagSet, args []string, minArgs, maxArgs int) error {
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return errUsage
	}
	if n := fs.NArg(); n < minArgs || n > maxArgs {
		fmt.Fprint(os.Stderr, usage)
		return errUsage
	}
	return nil
}

func stateDir() (string, error) {
	if dir := os.Getenv("REKKU_STATE_DIR"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "Application Support", "Rekku"), nil
}

func socketPath(dir string) string {
	return filepath.Join(dir, "rekku.sock")
}

func newClient() (control.Client, error) {
	dir, err := stateDir()
	if err != nil {
		return control.Client{}, err
	}
	return control.Client{Path: socketPath(dir)}, nil
}
