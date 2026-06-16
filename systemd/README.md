# systemd units (user services)

Plain `Type=simple` units that run the Go binaries — no tmux, no containers.
They assume the binaries are on the user's Nix profile and the repo lives at
`~/heimdall_py`.

> On NixOS, prefer the flake's `nixosModules.default` instead of these files —
> see the repo README.

## Install the binaries

```bash
cd ~/heimdall_py
nix profile install .#heimdall   # provides heimdall-control / -agent / -bot
```

## Configure

Create `~/heimdall_py/.env` (see `.env.example`) with at least `INFRA_API_KEY`,
`INFRA_API_URL`, and `DISCORD_TOKEN` (for the bot).

## Install the units (per machine)

```bash
mkdir -p ~/.config/systemd/user
ln -s ~/heimdall_py/systemd/heimdall-control.service ~/.config/systemd/user/
ln -s ~/heimdall_py/systemd/heimdall-agent.service   ~/.config/systemd/user/
ln -s ~/heimdall_py/systemd/heimdall-bot.service     ~/.config/systemd/user/
```

## Enable autostart (even before login)

```bash
sudo loginctl enable-linger "$USER"
systemctl --user daemon-reload
systemctl --user enable --now heimdall-control.service
systemctl --user enable --now heimdall-agent.service
systemctl --user enable --now heimdall-bot.service
```

## Notes

- The units load `.env` from the repo root; adjust paths if your repo lives
  elsewhere.
- The agent execs `nix run`; the unit's `PATH` includes the common Nix profile
  locations so `nix` resolves.
