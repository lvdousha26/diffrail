// Diffrail reviews a live Git worktree or a read-only snapshot in the local browser.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"time"
)

const version = "0.6.0"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "diffrail:", err)
		os.Exit(1)
	}
}

func run() (result error) {
	noOpen := flag.Bool("no-open", false, "print the local URL without opening a browser")
	readOnly := flag.Bool("read-only", false, "disable editing for this session")
	project := flag.Bool("project", false, "read a directory as a project, ignoring Git history")
	managed := flag.Bool("managed", false, "let a local host own the viewer through standard input")
	port := flag.Int("port", 0, "loopback port (default: pick an available port)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: diffrail [options] [directory | document | patch | GitHub-PR-URL]\n       diffrail [options] before after")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *showVersion {
		fmt.Println("Diffrail", version)
		return nil
	}
	if *managed {
		defer func() {
			if result != nil {
				result = errors.New("managed viewer failed")
			}
		}()
	}
	if flag.NArg() > 2 || *project && flag.NArg() > 1 || *managed && *noOpen || *port < 0 || *port > 65535 {
		flag.Usage()
		return errors.New("invalid input or options")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	repo, err := openSelection(ctx, flag.Args(), *project)
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		return err
	}
	defer listener.Close()
	host, token := listener.Addr().String(), rand.Text()
	server := &http.Server{
		Handler:           newHandler(host, token, repo, *readOnly),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	// The fragment is read by the app and never sent with static requests.
	url := "http://" + host + "/#" + token
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	if *managed {
		if err := manage(os.Stdin, os.Stdout, func() error { return openBrowser(url) }, stop); err != nil {
			return err
		}
	} else {
		fmt.Printf("Diffrail %s  ·  %s\n%s\nKeep this window open. Press Ctrl+C to stop.\n", version, repo.Dir, url)
		if !*noOpen {
			if err := openBrowser(url); err != nil {
				fmt.Fprintln(os.Stderr, "Open the link above in your browser.", err)
			}
		}
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

// A managed instance belongs to its parent's stdin pipe. Never send the
// viewer's access token, URL or workspace path up to the host.
func manage(input io.Reader, output io.Writer, open func() error, stop func()) error {
	if err := open(); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(output, "ready"); err != nil {
		return err
	}
	go func() {
		defer stop()
		lines := bufio.NewScanner(input)
		lines.Buffer(make([]byte, 16), 16)
		for lines.Scan() {
			if lines.Text() != "open" || open() != nil {
				return
			}
		}
	}()
	return nil
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
