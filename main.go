// Diffrail reviews a live Git worktree or a read-only snapshot on this computer.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/lvdousha26/diffrail/internal/desktop"
)

const version = "0.9.5"

//go:embed THIRD_PARTY_NOTICES.txt
var licenses string

func main() {
	desktop.AttachTerminal(false)
	if err := run(); err != nil {
		if _, writeErr := fmt.Fprintln(os.Stderr, "diffrail:", err); writeErr != nil {
			desktop.ShowError(err)
		}
		os.Exit(1)
	}
}

func run() (result error) {
	noOpen := flag.Bool("no-open", false, "print the local URL without opening a browser")
	browser := flag.Bool("browser", false, "use the system browser instead of a desktop window")
	readOnly := flag.Bool("read-only", false, "disable editing for this session")
	project := flag.Bool("project", false, "read a directory as a project, ignoring Git history")
	managed := flag.Bool("managed", false, "let a local host own the viewer through standard input")
	port := flag.Int("port", 0, "loopback port (default: pick an available port)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	showLicenses := flag.Bool("licenses", false, "print third-party licenses and exit")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: diffrail [options] [directory | document | patch | GitHub-PR-URL]\n       diffrail [options] before after")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *showLicenses {
		_, err := fmt.Print(licenses)
		return err
	}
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
	if flag.NArg() > 2 || *project && flag.NArg() > 1 || *noOpen && (*managed || *browser) || *port < 0 || *port > 65535 {
		flag.Usage()
		return errors.New("invalid input or options")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	native := desktop.Supported && !*managed && !*browser && !*noOpen
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		return err
	}
	defer listener.Close()
	host, token := listener.Addr().String(), rand.Text()
	source := &initialSource{ready: make(chan struct{})}
	load := func() {
		repo, err := openSelection(ctx, flag.Args(), *project)
		if err != nil {
			source.err = err
			close(source.ready)
			stop()
			return
		}
		a := newApp(repo, *readOnly)
		source.api = newSources(a)
		if native {
			go a.warmStart(ctx)
		}
		close(source.ready)
	}
	if native {
		go load()
	} else {
		// CLI and managed callers expect invalid arguments to fail before
		// a URL or a "ready" message is written.
		load()
		if source.err != nil {
			return source.err
		}
	}
	server := &http.Server{
		Handler:           localHandler(host, token, source),
		BaseContext:       func(net.Listener) context.Context { return ctx },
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
		if native {
			// Successful desktop sessions never print the private access URL.
			if err := desktop.Run(ctx, url, windowLabel(flag.Args())); err == nil || ctx.Err() != nil {
				stop()
			} else {
				desktop.AttachTerminal(true)
				fmt.Fprintln(os.Stderr, "WebView2 unavailable. Opening your browser.", err)
			}
			if err := source.wait(ctx); err != nil && !errors.Is(err, context.Canceled) {
				return err
			}
		}
		if ctx.Err() == nil {
			desktop.AttachTerminal(true)
			if err := launchBrowser(url, source.api.root.repo.Dir, *noOpen); err != nil {
				return err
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

// Publish the immutable source once to all first-load requests. Canceling
// a refresh must not block the next request or cancel the user's selection.
type initialSource struct {
	ready chan struct{}
	api   *sources
	err   error
}

func (s *initialSource) wait(ctx context.Context) error {
	select {
	case <-s.ready:
	case <-ctx.Done():
		// A failed selection publishes its error before closing the window.
		// A user close must not wait for an uninterruptible filesystem read.
		select {
		case <-s.ready:
		default:
			return ctx.Err()
		}
	}
	return s.err
}

func (s *initialSource) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := s.wait(r.Context()); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			fail(w, http.StatusGatewayTimeout, "source is still opening")
		} else if !errors.Is(err, context.Canceled) {
			fail(w, http.StatusServiceUnavailable, "unable to open source")
		}
		return
	}
	s.api.ServeHTTP(w, r)
}

func windowLabel(args []string) string {
	if len(args) == 0 {
		dir, _ := os.Getwd()
		return dir
	}
	name := args[len(args)-1]
	if strings.Contains(name, "://") {
		return "Diffrail"
	}
	return filepath.Base(name)
}

func launchBrowser(url, dir string, noOpen bool) error {
	if _, err := fmt.Printf("Diffrail %s  ·  %s\n%s\nKeep this window open. Press Ctrl+C to stop.\n", version, dir, url); err != nil {
		return errors.New("cannot print the local address")
	}
	if !noOpen {
		if err := openBrowser(url); err != nil {
			fmt.Fprintln(os.Stderr, "Open the link above in your browser.", err)
		}
	}
	return nil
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
