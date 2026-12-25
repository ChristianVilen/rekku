package main

import (
	"flag"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"rsc.io/qr"

	"rekku/internal/api"
	"rekku/internal/control"
)

const dateFormat = "2006-01-02 15:04"

func pairCommand(args []string) error {
	if err := parseFlags(flag.NewFlagSet("pair", flag.ContinueOnError), args, 0, 0); err != nil {
		return err
	}
	client, err := newClient()
	if err != nil {
		return err
	}
	code, err := client.Pair()
	if err != nil {
		return err
	}
	if !isTerminal(os.Stdout) {
		fmt.Println(code.URL)
		return nil
	}
	q, err := qr.Encode(code.URL, qr.M)
	if err != nil {
		return err
	}
	fmt.Print(renderQR(q))
	fmt.Printf("\nScan the code with the Rekku app, or open this URL on the device:\n%s\n\n", code.URL)
	fmt.Printf("Code: %s\n", code.Code)
	fmt.Printf("Expires at %s. The code works one time.\n", code.Expires.Local().Format(time.TimeOnly))
	return nil
}

func devicesCommand(args []string) error {
	fs := flag.NewFlagSet("devices", flag.ContinueOnError)
	if err := parseFlags(fs, args, 0, 2); err != nil {
		return err
	}
	client, err := newClient()
	if err != nil {
		return err
	}
	switch {
	case fs.NArg() == 0:
		return listDevices(client)
	case fs.NArg() == 2 && fs.Arg(0) == "rm":
		id := fs.Arg(1)
		if err := client.RemoveDevice(id); err != nil {
			return err
		}
		fmt.Printf("Removed device %s.\n", id)
		return nil
	default:
		fmt.Fprint(os.Stderr, usage)
		return errUsage
	}
}

func listDevices(client control.Client) error {
	devices, err := client.Devices()
	if err != nil {
		return err
	}
	if len(devices) == 0 {
		fmt.Println("No paired devices.")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tNAME\tPAIRED\tLAST SEEN")
	for _, d := range devices {
		lastSeen := "never"
		if !d.LastSeen.IsZero() {
			lastSeen = d.LastSeen.Local().Format(dateFormat)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", d.ID, d.Name, d.PairedAt.Local().Format(dateFormat), lastSeen)
	}
	return w.Flush()
}

func statusCommand(args []string) error {
	if err := parseFlags(flag.NewFlagSet("status", flag.ContinueOnError), args, 0, 0); err != nil {
		return err
	}
	client, err := newClient()
	if err != nil {
		return err
	}
	st, err := client.Status()
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 1, ' ', 0)
	// The justfile looks for "state: starting".
	fmt.Fprintf(w, "state:\t%s\n", st.State)
	fmt.Fprintf(w, "version:\t%s\n", st.Version)
	fmt.Fprintf(w, "pid:\t%d\n", st.PID)
	fmt.Fprintf(w, "started:\t%s\n", st.Started.Local().Format(time.DateTime))
	if st.State == control.StateStarting {
		if st.SignInURL != "" {
			fmt.Fprintf(w, "sign in at:\t%s\n", st.SignInURL)
		}
		return w.Flush()
	}
	fmt.Fprintf(w, "https name:\t%s\n", st.Host)
	fmt.Fprintf(w, "owner:\t%s\n", st.Owner)
	fmt.Fprintf(w, "paired devices:\t%d\n", st.Devices)
	if st.Chasm != "" {
		chasm := st.Chasm
		if st.ChasmMessage != "" {
			chasm += " (" + st.ChasmMessage + ")"
		}
		fmt.Fprintf(w, "chasm:\t%s\n", chasm)
	}
	return w.Flush()
}

func versionCommand(args []string) error {
	if err := parseFlags(flag.NewFlagSet("version", flag.ContinueOnError), args, 0, 0); err != nil {
		return err
	}
	fmt.Println("rekku", api.Version)
	return nil
}

func awakeCommand(args []string) error {
	fs := flag.NewFlagSet("awake", flag.ContinueOnError)
	if err := parseFlags(fs, args, 0, 1); err != nil {
		return err
	}
	client, err := newClient()
	if err != nil {
		return err
	}
	if fs.NArg() == 0 {
		st, err := client.AwakeStatus()
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 1, ' ', 0)
		state := "off"
		if st.Active {
			state = "on"
		}
		fmt.Fprintf(w, "keep-awake:\t%s\n", state)
		fmt.Fprintf(w, "active agents:\t%d\n", st.ActiveAgents)
		if !st.ManualUntil.IsZero() {
			fmt.Fprintf(w, "manual until:\t%s\n", st.ManualUntil.Local().Format(time.TimeOnly))
		}
		return w.Flush()
	}

	arg := fs.Arg(0)
	if arg == "off" {
		if _, err := client.AwakeOff(); err != nil {
			return err
		}
		fmt.Println("Keep-awake turned off.")
		return nil
	}

	d, err := time.ParseDuration(arg)
	if err != nil {
		return fmt.Errorf("invalid duration %q (use e.g. 30m, 2h, or off)", arg)
	}
	if d <= 0 || d > 24*time.Hour {
		return fmt.Errorf("duration must be greater than 0 and at most 24h")
	}
	if d < time.Second {
		return fmt.Errorf("duration must be at least 1s")
	}
	st, err := client.Awake(d)
	if err != nil {
		return err
	}
	fmt.Printf("Keeping the Mac awake until %s.\n", st.ManualUntil.Local().Format(time.TimeOnly))
	return nil
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
