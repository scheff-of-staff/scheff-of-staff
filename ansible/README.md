# Ansible provisioning

Provisions the Scheff of Staff control-plane host (Ubuntu Server 24.04 LTS).

## Prerequisites

- Target host reachable over Tailscale, by the MagicDNS name set in `vault_scheff_hostname`.
- the operator sudo user (`vault_scheff_user`) exists on the host with an SSH key authorized (you bootstrap this once at first boot — Ansible can rotate keys after).
- `ansible-core` >= 2.16 installed on your workstation, running on Python 3.11 or newer (the playbook's first check reads the secrets catalog, `config/secrets.toml`, with Python's `tomllib`).

## One-time setup

```bash
# 1. Install collection dependencies
ansible-galaxy collection install -r ansible/requirements.yml

# 2. Create your encrypted vault from the template: generates every
#    token, asks for the setup values, encrypts (scripts/vault_keys.py)
make vault-init

# 3. (Optional) Cache the vault password locally
echo 'your-vault-password' > ansible/.vault-password
chmod 600 ansible/.vault-password
# `.vault-password` is already in the repo .gitignore.
```

## Run the playbook

```bash
ansible-playbook -i ansible/inventory/hosts.yml ansible/site.yml \
  --ask-vault-pass
# or
ansible-playbook -i ansible/inventory/hosts.yml ansible/site.yml \
  --vault-password-file ansible/.vault-password
```

## Quick checks before running for real

```bash
ansible-playbook -i ansible/inventory/hosts.yml ansible/site.yml --syntax-check
ansible-playbook -i ansible/inventory/hosts.yml ansible/site.yml --check  # dry-run
ansible-inventory -i ansible/inventory/hosts.yml --graph
```

## Status

The playbook checks the host is Ubuntu 24.04 or later and that the vault is filled in, then runs these roles in order:

| Step | Role | Responsibility |
|---|---|---|
| 1 | `base_os` | hostname, timezone, SSH hardening, `unattended-upgrades`, UFW |
| 2 | `tailscale` | install + tagged auth join |
| 3 | `cockpit` | install, bind to `tailscale0` |
| 4 | `docker` | engine, compose plugin, daemon config (log rotation, live-restore) |
| 5 | `scheff_layout` | `/opt/scheff-of-staff/{config,data,vault,backups,scripts}`, `.env`, compose drop-in |
| 6 | `backup_cron` | daily backup systemd timer |

## Secrets policy

- `control_plane/vault.yml` is **ansible-vault encrypted** and gitignored; never commit it in the clear.
- `control_plane/vault.yml.example` is the plaintext template; committed as documentation.
- Files live in `ansible/group_vars/control_plane/` so Ansible auto-loads them — `group_vars/<group>/*.yml` is picked up for any host in `<group>`.
- `.vault-password` is **never** committed (already in `.gitignore`).
- Variables prefixed `vault_` are sourced from the encrypted file; consumed in role tasks as `{{ vault_* }}` and never echoed to logs.
