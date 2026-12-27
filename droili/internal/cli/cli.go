package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/yourname/droid/internal/project"
	"github.com/yourname/droid/internal/templates"
)

const version = "0.1.0"

func Execute(args []string) error {
	if len(args) == 0 {
		printHelp()
		return nil
	}

	switch args[0] {
	case "help", "-h", "--help":
		printHelp()
		return nil
	case "version", "-v", "--version":
		fmt.Printf("droid v%s\n", version)
		return nil
	case "init":
		return initCommand(args[1:])
	case "doctor":
		return doctorCommand()
	case "build":
		return runGradleCommand("build")
	case "assemble":
		return runGradleCommand("assembleDebug")
	case "run":
		return runCommand()
	case "logs":
		return logsCommand(args[1:])
	default:
		return fmt.Errorf("unknown command %q (run 'droid help')", args[0])
	}
}

func initCommand(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	templateName := fs.String("template", "compose", "project template (compose)")
	packageName := fs.String("package", "com.example.app", "Android application ID")
	force := fs.Bool("force", false, "allow writing into a non-empty directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: droid init [--template compose] [--package com.example.app] <project-name>")
	}
	if *templateName != "compose" {
		return fmt.Errorf("unknown template %q; available template: compose", *templateName)
	}

	name := fs.Arg(0)
	if err := project.ValidateProjectName(name); err != nil {
		return err
	}
	if err := project.ValidatePackageName(*packageName); err != nil {
		return err
	}

	dest, err := filepath.Abs(name)
	if err != nil {
		return err
	}
	if err := project.CheckDestination(dest, *force); err != nil {
		return err
	}

	source, err := templates.Files()
	if err != nil {
		return err
	}
	cfg := project.Config{
		Name:        filepath.Base(dest),
		PackageName: *packageName,
		PackagePath: strings.ReplaceAll(*packageName, ".", "/"),
	}
	if err := project.Generate(source, dest, cfg); err != nil {
		return err
	}

	fmt.Printf("\n  Created %s\n\n", filepath.Base(dest))
	fmt.Println("  Next steps:")
	fmt.Printf("    cd %s\n", filepath.Base(dest))
	fmt.Println("    droid doctor")
	fmt.Println("    droid build")
	fmt.Println()
	fmt.Println("  Note: the Gradle Wrapper JAR is not bundled in this CLI.")
	fmt.Println("  If system Gradle is installed, run: gradle wrapper")
	fmt.Println("  Otherwise, see the README for adding the official wrapper files.")
	return nil
}

func doctorCommand() error {
	fmt.Println("Droid environment check")
	fmt.Println()

	check := func(label, command string, args ...string) {
		path, err := exec.LookPath(command)
		if err != nil {
			fmt.Printf("  [missing] %-18s %s not found\n", label, command)
			return
		}
		fmt.Printf("  [found]   %-18s %s\n", label, path)
	}
	check("Java", "java")
	check("ADB", "adb")
	check("Gradle", "gradle")
	if sdk := os.Getenv("ANDROID_HOME"); sdk != "" {
		fmt.Printf("  [found]   %-18s %s\n", "ANDROID_HOME", sdk)
	} else if sdk := os.Getenv("ANDROID_SDK_ROOT"); sdk != "" {
		fmt.Printf("  [found]   %-18s %s\n", "ANDROID_SDK_ROOT", sdk)
	} else {
		fmt.Println("  [missing] ANDROID SDK      ANDROID_HOME / ANDROID_SDK_ROOT not set")
	}
	fmt.Println()
	fmt.Println("Droid does not install Java, the Android SDK, or Gradle.")
	fmt.Println("A project also needs the official Gradle Wrapper JAR to build with ./gradlew.")
	return nil
}

func runGradleCommand(task string) error {
	if _, err := os.Stat("gradlew"); err == nil {
		if runtime.GOOS == "windows" {
			return execCommand("gradlew.bat", task)
		}
		return execCommand("./gradlew", task)
	}
	if _, err := exec.LookPath("gradle"); err == nil {
		return execCommand("gradle", task)
	}
	return errors.New("Gradle Wrapper not found and system Gradle is not installed; see README")
}

func runCommand() error {
	if err := runGradleCommand("installDebug"); err != nil {
		return err
	}
	if _, err := exec.LookPath("adb"); err != nil {
		return errors.New("ADB not found; install Android platform-tools and add adb to PATH")
	}
	// The applicationId is read from the generated project config.
	cfg, err := project.ReadConfig("droid.json")
	if err != nil {
		return fmt.Errorf("could not read droid.json: %w", err)
	}
	return execCommand("adb", "shell", "monkey", "-p", cfg.PackageName, "-c", "android.intent.category.LAUNCHER", "1")
}

func logsCommand(args []string) error {
	if _, err := exec.LookPath("adb"); err != nil {
		return errors.New("ADB not found; install Android platform-tools and add adb to PATH")
	}
	cmdArgs := []string{"logcat"}
	if len(args) > 0 {
		cmdArgs = append(cmdArgs, args...)
	}
	return execCommand("adb", cmdArgs...)
}

func execCommand(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func printHelp() {
	fmt.Printf(`Droid v%s - Android development from your terminal

Usage:
  droid <command> [options]

Commands:
  init <name>       Create a Kotlin + Jetpack Compose project
  doctor            Check local Android development dependencies
  build             Run Gradle's build task
  assemble          Build the debug APK
  run               Build, install, and launch on a connected device
  logs [args...]    Stream Android logcat output
  version           Print version
  help              Show this help

Options:
  droid init --template compose --package com.example.app my-app
`, version)
}
