<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./.github/assets/ostrakon-symbol-dark.svg">
  <img src="./.github/assets/ostrakon-symbol-light.svg" alt="Ostrakon" width="96">
</picture>

# ostra

Client terminal de l'API [Ostrakon](https://github.com/ostrakon-app/ostrakon) : créer un compte,
envoyer des événements, lister les triggers, suivre les compteurs, gérer clés d'API, organisations
et panes (graphiques enregistrés sur les triggers et les groupes).

[![CI](https://img.shields.io/github/actions/workflow/status/ostrakon-app/ostra/ci.yml?branch=main&style=flat&label=CI)](https://github.com/ostrakon-app/ostra/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/ostrakon-app/ostra?style=flat)](https://github.com/ostrakon-app/ostra/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue?style=flat)](./LICENSE)
[![Go version](https://img.shields.io/github/go-mod/go-version/ostrakon-app/ostra?style=flat)](./go.mod)
[![Go Report Card](https://goreportcard.com/badge/github.com/ostrakon-app/ostra?style=flat)](https://goreportcard.com/report/github.com/ostrakon-app/ostra)

[Docs](https://docs.ostrakon.dev/fr/guides/cli/) · [Installation](#installation) · [Releases](https://github.com/ostrakon-app/ostra/releases) · [English version](./README.md)

</div>

Tout ce qu'il fait passe aussi par `curl` ; `ostra` évite la saisie et gère l'auth.

> [!NOTE]
> Statut : early.

## Installation

```bash
curl -fsSL https://raw.githubusercontent.com/ostrakon-app/ostra/main/install.sh | sh
```

- Installe la dernière [release](https://github.com/ostrakon-app/ostra/releases) dans `~/.local/bin`, sans sudo, après vérification de l'archive avec `SHA256SUMS`.
- `OSTRA_VERSION` choisit une autre release, `OSTRA_INSTALL_DIR` un autre dossier.
- Linux et macOS, amd64 et arm64. Demande `curl` ou `wget`.
- Avec Go : `go install github.com/ostrakon-app/ostra/cmd/ostra@latest`.

Compilation depuis les sources :

```bash
make build-cli    # -> bin/ostra
```

Go 1.25 ou plus. Vérifie avec `ostra version`.

## Premières commandes

Indique ton instance à ostra (il n'y a pas d'endpoint par défaut), crée une clé d'API dans l'app web
(Paramètres, Développeur, Clés API), puis :

```bash
ostra config set endpoint https://<ton instance>/api/v1   # ou --endpoint, ou OSTRA_ENDPOINT
export OSTRA_API_KEY=sk_...
ostra triggers list
ostra events send <trigger> --meta page=/home
```

Ou crée un compte / connecte-toi avec ton identifiant (nom d'utilisateur ou email) et ton mot de passe :

```bash
ostra register     # demande nom d'utilisateur, email et mot de passe, puis te connecte
ostra login        # demande nom d'utilisateur ou email et mot de passe
ostra login --sso  # connexion SSO via ton navigateur (ajoute --device pour valider depuis un autre appareil)
```

La sortie est un tableau dans un terminal et du JSON quand elle est redirigée. `-o json|table|csv`
la force.

## Mode hook

Pour les hooks git, les fonctions shell et les tâches cron, `--hook` envoie en arrière-plan, reste
silencieux et sort avec le code 0 quoi qu'il arrive, sauf avec `--strict` : l'appelant n'est pas
ralenti et n'échoue pas sur une erreur d'ostra :

```bash
ostra events send pc-hit --hook --meta-str cmd="$cmd" --meta exit=$?
```

## Documentation

Les guides sont sur le site de documentation, la référence des commandes est dans ce repo :

- [Guide CLI](https://docs.ostrakon.dev/fr/guides/cli/) (curl et ostra côte à côte)
- [Authentification](https://docs.ostrakon.dev/fr/guides/authentication/)
- [Clés d'API](https://docs.ostrakon.dev/fr/guides/api-keys/)
- [Événements en temps réel](https://docs.ostrakon.dev/fr/guides/events/)

La référence des commandes (flags, codes de sortie, config) n'existe qu'en anglais :
[docs/cli/ostra.md](./docs/cli/ostra.md).

## Licence

MIT, voir [LICENSE](./LICENSE). Le serveur auquel il parle est sous AGPL-3.0, dans
[ostrakon-app/ostrakon](https://github.com/ostrakon-app/ostrakon).

Contribuer : [CONTRIBUTING.md](./CONTRIBUTING.md) (en anglais). Sécurité : [SECURITY.md](./SECURITY.md).
