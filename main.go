// Diffrail reviews the changes in one local Git worktree.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"time"

	"github.com/lvdousha26/diffrail/internal/review"
)

const version = "0.1.0"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "diffrail:", err)
		os.Exit(1)
	}
}

func run() error {
	noOpen := flag.Bool("no-open", false, "print the local URL without opening a browser")
	readOnly := flag.Bool("read-only", false, "disable editing for this session")
	port := flag.Int("port", 0, "loopback port (default: pick an available port)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: diffrail [options] [repository or subdirectory]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *showVersion {
		fmt.Println("Diffrail", version)
		return nil
	}
	if flag.NArg() > 1 || *port < 0 || *port > 65535 {
		flag.Usage()
		return errors.New("expected one directory and a port between 0 and 65535")
	}
	dir := "."
	if flag.NArg() == 1 {
		dir = flag.Arg(0)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	repo, err := openRepo(ctx, dir)
	if err != nil && runtime.GOOS == "windows" && flag.NArg() == 0 && !*noOpen && interactive() {
		// An Explorer double-click starts us in the executable's directory.
		fmt.Fprintln(os.Stderr, err)
		fmt.Print("Drag a Git folder here and press Enter: ")
		line, readErr := bufio.NewReader(os.Stdin).ReadString('\n')
		if readErr == nil {
			if path := strings.Trim(strings.TrimSpace(line), `"`); path != "" {
				repo, err = openRepo(ctx, path)
			}
		}
	}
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
	fmt.Printf("Diffrail %s  ·  %s\n%s\nKeep this window open. Press Ctrl+C to stop.\n", version, repo.Dir, url)
	if !*noOpen {
		if err := openBrowser(url); err != nil {
			fmt.Fprintln(os.Stderr, "Open the link above in your browser.", err)
		}
	}

	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

func openRepo(ctx context.Context, dir string) (*review.Repo, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return review.Open(ctx, dir)
}

func interactive() bool {
	info, err := os.Stdin.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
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
