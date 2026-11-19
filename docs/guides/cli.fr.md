# CLI (bctl)

`bctl` est le client en ligne de commande de BeCounted. L'API reste le produit : tout ce que fait `bctl` se fait aussi avec `curl`. Ce guide montre les deux côte à côte, pour la même requête.

Référence complète des commandes et des options : [`docs/cli/bctl.md`](https://github.com/hokanosekai/becounted/blob/main/docs/cli/bctl.md) dans le dépôt.

## Installer

```bash
curl -fsSL https://ostrakon.dev/install.sh | sh
```

Le script installe la version déployée sur le site dans `~/.local/bin` (sans sudo) après avoir vérifié le checksum de l'archive. Rien n'est téléchargé depuis GitHub : les binaires sont servis par le site sous `/bctl/`. Seule la version actuellement déployée est servie. Linux et macOS, amd64 et arm64. Vérifiez l'installation :

```bash
bctl version
```

Autres voies :

- **Téléchargement manuel** : archives `bctl_<version>_<os>_<arch>.tar.gz` et `SHA256SUMS` sous `https://ostrakon.dev/bctl/<version>/` (`/bctl/latest/VERSION` donne la version déployée ; les liens sont aussi dans Paramètres > À propos). Vérifiez avec `sha256sum --ignore-missing -c SHA256SUMS` (macOS : `shasum -a 256 -c SHA256SUMS`). `SHA256SUMS` vient du même site que les archives : il détecte un fichier corrompu, pas un site compromis.
- **Version plus ancienne** : seule la version déployée est servie. Les anciennes sont dans les releases GitHub pour les personnes qui ont accès au dépôt, sinon `go install`.
- **Go** : `go install github.com/hokanosekai/becounted/api/cmd/bctl@main` (ou `@<commit>`). `@vX.Y.Z` ne fonctionne pas pour ce sous-module : `install.sh` est la voie officielle.

### Mettre à jour bctl

```bash
bctl update            # installe la version déployée sur le site (vOLD -> vNEW)
bctl update --check    # regarde seulement : code 10 s'il existe une mise à jour
```

La commande lit `/bctl/latest/VERSION`, vérifie le checksum de l'archive, puis remplace le binaire en place (écriture à côté, puis renommage). Si le binaire est dans un dossier non inscriptible (chemin système, gestionnaire de paquets), rien n'est modifié : relancez `install.sh` ou utilisez `sudo`. Un build de dev (`dev`, `git describe`) refuse sans `--force`. Seule la version déployée est servie. Pas de mise à jour automatique, `BCTL_BASE_URL` change la racine des téléchargements. Détails : [`docs/cli/bctl.md`](https://github.com/hokanosekai/becounted/blob/main/docs/cli/bctl.md).

### Complétion du shell

```bash
source <(bctl completion bash)                              # bash, session courante
source <(bctl completion zsh)                               # zsh, session courante
bctl completion fish | source                               # fish, session courante
bctl completion fish > ~/.config/fish/completions/bctl.fish # fish, permanent
```

Pour les autres cas permanents (bash, zsh), `bctl completion <shell> --help` donne les instructions.

## S'authentifier avec une clé API

Pour un script, un hook ou un serveur, utilisez une clé API (voir [Clés API](./api-keys.fr.md)). Créez-la dans l'interface web (**Paramètres** > **Développeur** > **Clés API**) ou avec `bctl` après un `bctl login` :

```bash
bctl api-keys create --name mon-script --scopes "trigger:hit:*"
```

La clé n'est affichée qu'une fois. Le scope `trigger:hit:<id>` (ou `trigger:hit:*`) suffit pour envoyer des événements.

Rangez-la dans un fichier lisible par vous seul, puis pointez `bctl` dessus :

```bash
mkdir -p ~/.config/bctl
(umask 077; printf '%s' "sk_..." > ~/.config/bctl/key)
bctl config set api_key_file ~/.config/bctl/key
```

Ou passez-la par l'environnement : `export BCTL_API_KEY=sk_...`. Évitez `--api-key sk_...` : les arguments de la ligne de commande sont visibles des autres utilisateurs de la machine.

Avec `curl`, la clé part dans l'en-tête `X-API-Key`. Dans les exemples suivants :

```bash
BC_URL=https://ostrakon.dev/api/v1
BC_KEY=sk_...                       # votre clé API
TRIGGER=<uuid-du-trigger>
```

## Recette 1 : un événement simple

```bash
# curl
curl -X POST "$BC_URL/triggers/$TRIGGER/events" \
  -H "X-API-Key: $BC_KEY" \
  -H "Content-Type: application/json" \
  -d '{}'

# bctl
bctl events send "$TRIGGER"
```

## Recette 2 : des métadonnées typées

```bash
# curl
curl -X POST "$BC_URL/triggers/$TRIGGER/events" \
  -H "X-API-Key: $BC_KEY" \
  -H "Content-Type: application/json" \
  -d '{"metadata": {"source": "deploy", "duration_ms": 1840, "ok": true}}'

# bctl
bctl events send "$TRIGGER" \
  --meta source=deploy --meta duration_ms=1840 --meta ok=true
```

Avec `--meta`, une valeur qui est du JSON valide part typée : `1840` est un nombre, `true` un booléen, `deploy` une chaîne. Pour forcer une chaîne (une version `1.0`, un identifiant numérique), utilisez `--meta-str version=1.0`. Pour un objet complet, `--meta-json '{"a": 1}'`, ou `--meta-json -` pour le lire sur l'entrée standard :

```bash
echo '{"source": "cron", "n": 3}' | bctl events send "$TRIGGER" --meta-json -
```

## Recette 3 : envoyer sans jamais gêner (hook git, fonction shell)

Un hook ne doit ni ralentir votre commande ni échouer si le réseau est coupé.

```bash
# curl : en arrière-plan, limité à 3 s, silencieux (jq échappe les valeurs)
curl -fsS -m 3 -X POST "$BC_URL/triggers/$TRIGGER/events" \
  -H "X-API-Key: $BC_KEY" \
  -H "Content-Type: application/json" \
  -d "$(jq -nc --arg repo "$(basename "$PWD")" --arg branch "$(git branch --show-current)" \
        '{metadata: {repo: $repo, branch: $branch}}')" >/dev/null 2>&1 &

# bctl : un alias plutôt que l'UUID, puis --hook
bctl config set alias.commits "$TRIGGER"
bctl events send commits --hook \
  --meta-str repo="$(basename "$PWD")" --meta-str branch="$(git branch --show-current)"
```

`--hook` rend l'envoi silencieux, toujours en code de sortie 0, et le détache en arrière-plan (retour en quelques millisecondes). Il ajoute `host` et `ts` aux métadonnées. Les échecs ne sont pas perdus : ils sont ajoutés à `~/.local/state/bctl/failed.log` (les 200 dernières lignes). Avec `--strict`, `bctl` reste au premier plan et renvoie les vrais codes de sortie.

Un hook git, `.git/hooks/post-commit` :

```bash
#!/bin/sh
bctl events send commits --hook \
  --meta-str repo="$(basename "$PWD")" --meta-str branch="$(git branch --show-current)"
```

Une fonction shell (bash, zsh) :

```bash
hit() { bctl events send pc-hit --hook --meta-str cmd="$1" --meta exit="${2:-0}"; }
```

## Lire ses données

```bash
# curl
curl -H "X-API-Key: $BC_KEY" "$BC_URL/triggers/$TRIGGER/stats?from=now-24h&interval=1h"

# bctl
bctl events stats "$TRIGGER" --from now-24h --interval 1h
```

La lecture demande le scope `trigger:stats:<id>`. Quand la sortie est redirigée (pipe), `bctl` écrit du JSON ; dans un terminal, un tableau. `-o json`, `-o table` ou `-o csv` (commandes tabulaires) forcent le format.

## Quand préférer curl

- Un serveur ou un conteneur où vous ne pouvez rien installer : `curl` suffit, c'est la même API.
- Zéro dépendance : un script d'une ligne dans un cron ou une CI, sans télécharger de binaire.
- Un langage qui a déjà son client HTTP : appelez l'API directement.

Préférez `bctl` quand vous envoyez depuis un poste de travail ou un hook (alias, métadonnées typées sans JSON à échapper à la main, envoi détaché, journal des échecs) ou quand vous administrez triggers, groupes et clés depuis le terminal.

## Codes de sortie

| Code | Sens |
|------|------|
| 0 | Succès |
| 1 | Erreur générale (400, 5xx, option invalide, réseau) |
| 2 | Non authentifié (401) |
| 3 | Interdit (403) |
| 4 | Introuvable (404) |
| 5 | Conflit (409) |
| 6 | Limite de débit (429) |
| 7 | Délai dépassé (`--timeout`, 10 s par défaut) |
| 10 | `update --check` : une mise à jour existe (pas une erreur) |
