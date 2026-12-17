package main

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"syscall"
	"time"

	"hz/internal/web"
)

// serveCmd наблюдает за файлами выбранных проектов. Для просмотра не нужны CLI агентов.
func serveCmd(args []string) error {
	flags := flag.NewFlagSet("hz serve", flag.ContinueOnError)
	port := flags.Int("port", 8080, "локальный порт, 0 для автоматического выбора")
	config := flags.String("config", "", "файл со списком репозиториев (по умолчанию ~/.config/hz/config.yaml)")
	auto := flags.Bool("auto", false, "подключать проекты при hz new и hz review")
	local := flags.Bool("local", false, "показать только текущий репозиторий")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "hz serve [--port N] [--auto | --config PATH | --local]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *port < 0 || *port > 65535 {
		return errors.New("hz serve [--port N] [--auto | --config PATH | --local], порт от 0 до 65535")
	}
	if (*local && *auto) || ((*local || *auto) && *config != "") {
		return errors.New("выбери один режим: --auto, --local или --config")
	}
	var projects func() []web.Repository
	if *auto {
		d := &discovery{}
		projects = d.snapshot
		defer d.close()
	} else {
		var paths map[string]string
		if !*local {
			var err error
			paths, err = boardConfig(*config)
			if err != nil {
				return err
			}
		}
		repos, err := openRepos(paths)
		if err != nil {
			return err
		}
		defer closeRepos(repos)
		projects = func() []web.Repository { return repos }
	}
	explicitPort := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "port" {
			explicitPort = true
		}
	})
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", *port))
	if !explicitPort && errors.Is(err, syscall.EADDRINUSE) {
		ln, err = net.Listen("tcp4", "127.0.0.1:0")
	}
	if err != nil {
		return fmt.Errorf("не удалось открыть порт %d, попробуй hz serve --port 0: %w", *port, err)
	}
	defer ln.Close()
	addr := ln.Addr().String()
	srv := http.Server{Handler: web.Handler(projects, addr), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute}
	fmt.Println("Доска задач")
	if *auto {
		fmt.Println("Проекты появятся после hz new или hz review.")
	}
	for _, repo := range projects() {
		if repo.Root != nil {
			fmt.Println(" ", repo.Name, repo.Root.Name())
		}
	}
	fmt.Printf("http://%s/\nЗадачи доступны для просмотра, сценарии можно редактировать. Остановить сервер можно клавишами Ctrl-C.\n", addr)
	return srv.Serve(ln)
}
