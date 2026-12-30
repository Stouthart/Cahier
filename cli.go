package main

import (
	"bufio"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/term"
)

// The commands: cahier passwd [-data folder] [-password file] sets a new password from the computer Cahier runs on, for
// the day the old one is forgotten (in Docker: docker exec -it <name> /cahier passwd). Everything else, the first
// password and changing it, is done in the browser. cahier mcp is Claude Desktop's way to Cahier (mcpbridge.go).

// runCommand runs the command args names and reports whether it was one.
func runCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	var err error
	switch args[0] {
	case "passwd":
		err = cmdPasswd(args[1:], os.Stdin, os.Stdout)
	case "mcp":
		err = cmdMCP(args[1:], os.Stdin, os.Stdout)
	default:
		return false
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cahier "+args[0]+":", err)
		os.Exit(1)
	}
	return true
}

// cmdPasswd sets the password for signing in: asked for twice with nothing shown when there is a terminal, or read as
// one line from the input when there is not. The file is the one Cahier reads: the one -password names, else the one
// in the data folder -data names, as Cahier has it; by default the working folder.
func cmdPasswd(args []string, in *os.File, out io.Writer) error {
	var file, data string
	fs := flag.NewFlagSet("passwd", flag.ContinueOnError)
	fs.StringVar(&file, "password", "", "the password `file` (default: password in the data folder)")
	fs.StringVar(&data, "data", ".", "the data `folder`, which the password file is in")
	if err := fs.Parse(args); err != nil {
		return err
	}
	file = cmp.Or(file, filepath.Join(data, "password"))
	var pw string
	if term.IsTerminal(int(in.Fd())) {
		fmt.Fprint(out, "New password: ")
		a, err := term.ReadPassword(int(in.Fd()))
		fmt.Fprintln(out)
		if err != nil {
			return err
		}
		fmt.Fprint(out, "Again: ")
		b, err := term.ReadPassword(int(in.Fd()))
		fmt.Fprintln(out)
		if err != nil {
			return err
		}
		if string(a) != string(b) {
			return errors.New("the two aren't the same")
		}
		pw = string(a)
	} else {
		line, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && line == "" {
			return errors.New("no password on the input")
		}
		pw = strings.TrimRight(line, "\r\n")
	}
	if _, err := setPassword(file, pw); err != nil {
		return err
	}
	fmt.Fprintf(out, "Password set (%s). Every browser signed in before has to sign in again.\n", file)
	return nil
}
