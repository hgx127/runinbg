package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	switch os.Args[1] {
	case "loop":
		loop(os.Args[2:])
	case "tree":
		tree(os.Args[2:])
	case "exit":
		delay, _ := time.ParseDuration(os.Args[2])
		code, _ := strconv.Atoi(os.Args[3])
		time.Sleep(delay)
		fmt.Fprintln(os.Stdout, "test process output")
		fmt.Fprintln(os.Stderr, "test process error output")
		os.Exit(code)
	default:
		os.Exit(2)
	}
}

func loop(args []string) {
	if file := option(args, "--record"); file != "" {
		data, _ := json.Marshal(args)
		_ = os.WriteFile(file, data, 0o600)
	}
	ticks := 0
	for {
		fmt.Printf("tick=%d args=%q\n", ticks, args)
		ticks++
		time.Sleep(50 * time.Millisecond)
	}
}

func tree(args []string) {
	pidFile := option(args, "--pid-file")
	exe, err := os.Executable()
	if err != nil {
		panic(err)
	}
	child := exec.Command(exe, "loop")
	child.Stdout = os.Stdout
	child.Stderr = os.Stderr
	if err := child.Start(); err != nil {
		panic(err)
	}
	_ = os.WriteFile(pidFile, []byte(strconv.Itoa(child.Process.Pid)), 0o600)
	fmt.Printf("parent=%d child=%d\n", os.Getpid(), child.Process.Pid)
	_ = child.Wait()
}

func option(args []string, name string) string {
	for i := range args {
		if args[i] == name && i+1 < len(args) {
			path := args[i+1]
			absolute, err := filepath.Abs(path)
			if err == nil {
				return absolute
			}
			return path
		}
	}
	return ""
}
