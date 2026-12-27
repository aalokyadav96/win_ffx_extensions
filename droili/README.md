# Droid

Droid is a Go-based, single-binary CLI for creating and managing Android projects
without requiring Android Studio. v0.1 focuses on generating a Kotlin + Jetpack
Compose project from templates embedded in the executable.

## Features

- Embedded project templates using Go's `embed.FS`
- `droid init` project scaffolding
- Project and application ID validation
- `droid doctor` environment checks
- Gradle build and debug APK tasks
- ADB install/launch and logcat helpers

## Requirements

- Go 1.22+ to build Droid
- For Android builds: JDK 17, Android SDK (Platform 35), Android Build Tools,
  Android Platform-Tools, and the official Gradle Wrapper files in the generated project

Droid does not bundle Java, the Android SDK, ADB, or Gradle distributions. The
generated app is a normal Gradle Android project and can also be opened in Android Studio.

## Build the CLI

```sh
go test ./...
go build -o droid ./cmd/droid
```

Windows:

```powershell
go build -o droid.exe ./cmd/droid
```

## Usage

```sh
droid init my-app
droid init --package dev.example.myapp my-app
droid doctor

cd my-app
gradle wrapper --gradle-version 8.11.1
droid build
droid assemble
droid run
droid logs
```

The Gradle Wrapper JAR is intentionally not included in this repository's embedded
template. The official wrapper JAR is a Gradle-distributed binary; generate it with
an installed Gradle version using the command above. After that, the project can
use `./gradlew` without requiring a system Gradle installation.

## Commands

| Command | Description |
| --- | --- |
| `init <name>` | Generate a Compose project |
| `doctor` | Check Java, SDK environment variables, ADB, and Gradle |
| `build` | Run Gradle `build` |
| `assemble` | Run `assembleDebug` |
| `run` | Install debug APK and launch it on a connected device |
| `logs` | Stream `adb logcat` |
| `version` | Print version |

## Notes

- `droid run` expects a connected device or running emulator.
- `droid run` currently launches the app using the package name in `droid.json`.
- `droid dev` and incremental deploy are planned, not implemented in v0.1.
