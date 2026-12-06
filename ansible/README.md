# Ansible provisioning

Provisions the Scheff of Staff control-plane host (Ubuntu Server 24.04 LTS).

## Prerequisites

- Target host reachable over Tailscale, by the MagicDNS name set in `scheff_hostname` (settings).
- the operator sudo user (`scheff_user`) exists on the host with an SSH key authorized (you bootstrap this once at first boot — Ansible can rotate keys after).
- `ansible-core` >= 2.16 installed on your workstation, running on Python 3.11 or newer (the deploy reads the secrets catalog, `config/secrets.toml`, with Python's `tomllib`).

## One-time setup

```bash
ansible-galaxy collection install -r ansible/requirements.yml
make settings-init
```

`make settings-init` writes the deploy's settings to
`group_vars/control_plane/settings.yml` (gitignored): sudo user,
timezone, tailnet, host name, SSH public keys. There's no Ansible vault
and no vault password: the secrets live in the store on the server
([docs/secrets.md](../docs/secrets.md)), created there with
`make secrets-init`.

## Run the playbook

```bash
make deploy
```

It runs `ansible-playbook -i ansible/inventory/hosts.yml ansible/site.yml`
after checking `settings.yml` exists and no vault is left in
`group_vars` (an install from before the store runs `make secrets-switch`
once). On a server without a store it stops after installing
`scheff-secrets` and says what to run there.

## Quick checks before running for real

```bash
ansible-playbook -i ansible/inventory/hosts.yml ansible/site.yml --syntax-check
ansible-playbook -i ansible/inventory/hosts.yml ansible/site.yml --check  # dry-run
ansible-inventory -i ansible/inventory/hosts.yml --graph
```

## Status

The playbook checks the host is Ubuntu 24.04 or later and that the settings are filled in, then runs these roles in order:

| Step | Role | Responsibility |
|---|---|---|
| 1 | `base_os` | hostname, timezone, SSH hardening, `unattended-upgrades`, UFW |
| 2 | `tailscale` | install + tagged auth join |
| 3 | `cockpit` | install, bind to `tailscale0` |
| 4 | `docker` | engine, compose plugin, daemon config (log rotation, live-restore) |
| 5 | `scheff_layout` | `/opt/scheff-of-staff/{config,data,vault,backups,scripts}`, `.env` (settings), `scheff-secrets` and `secrets.env` (from the store), compose drop-in |
| 6 | `backup_cron` | daily backup systemd timer |
| 7 | `morning_brief_cron` | the morning brief's systemd timer |

## Secrets policy

- No plaintext secret is in this directory or stored on the controller. They live in the
  secrets store on the server (`/opt/scheff-of-staff/secrets/store.age`,
  age-encrypted; [docs/secrets.md](../docs/secrets.md)), and the deploy
  has `scheff-secrets render` write them into `secrets.env` there.
- `group_vars/control_plane/settings.yml` holds settings, not secrets,
  and is gitignored because it names your machines;
  `settings.yml.example` is the committed template.
- The Tailscale auth key, needed once to join a new host, is asked for
  (hidden) when the host isn't on the tailnet, and not kept.
- `vault.yml` / `vault.yml.example` are the old Ansible vault, used only
  by `make secrets-switch` (and `secrets-import`) to move an existing
  install's secrets into the store; the switch moves the vault to
  `ansible/retired-vault.yml`, still encrypted and gitignored.
