# UBERMOSH Trainer (Linux)

Trainer cheat menu for all UBERMOSH games on Linux (native Linux build and Proton, X11).

|                                                  |                                               |                                             |
| ------------------------------------------------ | --------------------------------------------- | ------------------------------------------- |
| ![menu](screenshots/01-menu-main.jpg)            | ![immortal](screenshots/02-menu-immortal.jpg) | ![ingame](screenshots/03-gameplay-menu.jpg) |
| F10 menu in the main menu                        | Immortal page, HP list                        | F10 menu in a round, Immortal ON            |
| ![score](screenshots/04-gameplay-score-page.jpg) | ![hud](screenshots/05-gameplay-hud.jpg)       |                                             |
| Score page, observation starts                   | Round with the trainer running                |                                             |
| ![play1](screenshots/06-gameplay-1.jpg)          | ![play2](screenshots/07-gameplay-2.jpg)       |                                             |
| Gameplay                                         | Gameplay                                      |                                             |

Only for Linux, tested in Linux: Devuan GNU/Linux 6 (excalibur) x86_64

## Features

| Key | What                                           |
| --- | ---------------------------------------------- |
| 1   | Immortal: no life is lost, found automatically |
| 2   | Double score: every kill counts x2             |
| 3   | Quadruple score: every kill counts x4          |
| 4   | Octuple score: every kill counts x8            |

The game is detected on its own, and so are the life value and the score counter.
Immortal may kept active even after closing game on next game session.
Score multiplier may not working due to game memory changes.

## Requirements

- Linux, any UBERMOSH game (native or Proton)
- X11 session (the menu does not work on pure Wayland)
- [mise](https://mise.jdx.dev)
- `~/.local/bin` in your PATH (or use the full path in the launch option)

## Install

With [mise](https://mise.jdx.dev):

```sh
mise use -g github:selene466/ubermosh-trainer-linux@latest
```

Or install from source (Go 1.27+):

```sh
mise install-local
```

Writes `./dist/ubermosh-trainer`, auto install to `~/.local/bin/ubermosh-trainer`.

## Setup

Steam > right click the game > Properties > General > Launch Options:

```
ubermosh-trainer %command%
```

"command not found"? Use the full path: `/home/USERNAME/.local/bin/ubermosh-trainer %command%`

Start the game, start a round, press **F10**.

Launch option, mise may need its shims:

```
~/.local/share/mise/shims/ubermosh-trainer %command%
```

## Use

- **F10** opens and closes the menu. Press the number key of a line to pick it, the menu closes after the pick.
- **Immortal (1):** the trainer looks for your lives while you play. It locks on after the first hit you take, then no hit costs a life. The HP page (Kensai 6, Gunner 3, any mod) is optional: pick the number to speed up the search, Tab turns it off, F8 resets.
- **Score x2 / x4 / x8 (2, 3, 4):** needs Immortal on first. Press 1 on the page and play about 8 seconds: the trainer watches the score on screen, finds the counter and multiplies it.
- F10 only works while a game window of this trainer has focus. Some builds need a double alt+tab to give the game focus.

## If something is wrong

- **F10 does nothing:** the launch option is wrong, or another trainer instance holds F10 (close the other games first). Check `~/.cache/ubermosh-trainer.log`.
- **Immortal does not lock:** take one hit with a clean round, the log shows `hunt: locked at N`.
- **Score does not multiply:** turn Immortal on first, wait the 8 seconds, kill something. The log shows the `best` match, 80% or more is used.
- **Game slows down at high score:** more enemies on screen, it is the game, not the trainer.

## Develop

    mise run build      # -> dist/ubermosh-trainer
    mise run vet
    mise run clean

Layout: `cmd/` entry point, `internal/trainer` memory scan, immortal hunt and score multiplier, `internal/ui` X11 menu. Debug socket: set `TRAINER_DEBUG=<path>`, `TRAINER_PID` forces the game pid.

## License

[MIT](LICENSE). This covers the trainer code.
