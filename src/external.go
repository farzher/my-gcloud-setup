package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
)

type externalAction int

const (
	externalNone externalAction = iota
	externalSSH
	externalPi
	externalPicogram
)

func runExternalSession(action externalAction, cfg config) error {
	var name, command string
	switch action {
	case externalSSH:
		name = "SSH"
	case externalPi:
		name = "Pi"
		command = "cd /website/app && exec pi"
	case externalPicogram:
		name = "Picogram"
		command = picogramCommand(cfg)
	default:
		return nil
	}

	cmd, err := interactiveSSH(cfg, command)
	if err != nil {
		return err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr

	// Bubble Tea has just released the console. Discard pending menu key events
	// so they cannot become input to the remote program.
	flushConsoleInput()
	fmt.Print("\x1b[2J\x1b[H")
	fmt.Printf("cloud · %s\n\n", name)

	// On Windows Ctrl+C is delivered to every process attached to the console.
	// Catch it in cloud while the child owns the terminal; SSH/Pi receives
	// its own console event and can handle it normally.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	if action == externalPi || action == externalPicogram {
		err = connectChatGPT(cfg)
	}
	if err == nil {
		err = cmd.Run()
	}
	signal.Stop(interrupts)

	flushConsoleInput()

	// Ctrl+C is a normal way to leave Pi/Picogram and return to cloud.
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 130 {
		err = nil
	}
	// Leave remote diagnostics visible until the user dismisses the error.
	if err == nil {
		fmt.Print("\x1b[2J\x1b[H")
	}
	return err
}
