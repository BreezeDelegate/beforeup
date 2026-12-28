<img src="assets/readme-banner.webp" alt="BeforeUp : contrôles Docker Compose avant déploiement" width="100%">

<p align="center">
  <a href="https://github.com/BreezeDelegate/beforeup/releases/latest"><img alt="Dernière version stable" src="https://img.shields.io/github/v/release/BreezeDelegate/beforeup?label=stable%20release" /></a>
  <img alt="Licence MIT" src="https://img.shields.io/github/license/BreezeDelegate/beforeup" />
</p>

[English](README.md)

`docker compose config` vous dit qu'un fichier Compose est valide. Il ne vous dit pas qu'un port est déjà pris, qu'un dossier monté est absent, ou que votre prochain `up` va changer un volume. BeforeUp le fait, avant le déploiement.

C'est un petit outil en ligne de commande, avec deux commandes. Les deux se contentent de lire : elles ne démarrent, n'arrêtent, ne téléchargent, ne construisent et ne modifient rien.

- `beforeup check` regarde la machine : ports occupés, dossiers absents, accès à Docker, espace disque, et réglages risqués comme le mode privilégié.
- `beforeup compare` fait la même chose, puis compare votre fichier aux conteneurs déjà en marche : ports, montages, environnement et images.

## Exemple

Le site tourne. J'ai changé un port, un dossier et une variable dans son fichier Compose :

```text
$ beforeup compare -f compose.yaml
BeforeUp / shop

PASS    COMPOSE         Docker Compose configuration is valid.
WARNING ENV_CHANGED     1 declared environment setting(s) differ from the running container.
        Service: web
WARNING PORT_ADDED      Proposed published port is not used by the running service: 127.0.0.1:18081/tcp
        Service: web
WARNING MOUNT_SOURCE_CHANGED 1 proposed data mount source(s) differ from the running service.
        Service: web
```

*Extrait : le vrai rapport donne aussi un conseil pour chaque avertissement. Les messages de l'outil sont en anglais.*

Voici `check` sur un fichier que Compose accepte, avec un port occupé et un dossier absent ([MP4](assets/demo-preflight.mp4)) :

![Terminal : Docker Compose accepte le fichier, puis BeforeUp signale un port occupé et un dossier absent](assets/demo-preflight.gif)

## Installation

Il faut Linux, Docker avec Compose v2, et `ss` (paquet `iproute2`).

**Debian ou Ubuntu, amd64.** Téléchargez `beforeup_0.4.6_amd64.deb` et `SHA256SUMS` depuis la [version v0.4.6](https://github.com/BreezeDelegate/beforeup/releases/tag/v0.4.6), puis :

```sh
sha256sum -c SHA256SUMS --ignore-missing
sudo apt install ./beforeup_0.4.6_amd64.deb
```

**Autres systèmes Linux.** La même page propose des archives `amd64` et `arm64`. Avec Go 1.24 ou plus récent, vous pouvez aussi le compiler :

```sh
git clone https://github.com/BreezeDelegate/beforeup.git
cd beforeup
go build -o beforeup .
```

**Windows.** Une [version expérimentale](docs/windows-preview.md) existe pour Docker Desktop avec des conteneurs Linux. Elle ne contrôle ni les ports, ni les dossiers, ni le disque de la machine.

En savoir plus (en anglais) : [installation](docs/install.md), [systèmes testés](docs/platform-support.md).

## Utilisation

Lancez-le dans le dossier de votre projet Compose :

```sh
beforeup check
beforeup compare
beforeup check -f compose.yaml -f override.yaml --env-file staging.env --profile debug
beforeup compare --strict --format json
```

`-f`, `--env-file` et `--profile` fonctionnent comme dans Docker Compose et peuvent être répétés. BeforeUp avertit sous 2 Gio d'espace libre ; changez ce seuil avec `--min-free-gib N`, ou mettez `0` pour le désactiver.

Un **blocage** (`BLOCKER`) empêchera le déploiement. Un **avertissement** (`WARNING`) mérite un coup d'œil, mais peut être normal. La [liste des diagnostics](docs/findings.md) (en anglais) les explique un par un.

| Code de sortie | Signification |
| --- | --- |
| `0` | Aucun blocage. Il peut y avoir des avertissements. |
| `1` | Au moins un blocage, ou un avertissement avec `--strict`. |
| `2` | Le projet n'a pas pu être lu, ou la commande est incorrecte. |

Pour un déploiement automatisé, voir le [guide CI](docs/ci.md) (en anglais).

## Limites

- Un rapport sans anomalie ne garantit pas un déploiement réussi. BeforeUp ne peut pas savoir si une image se téléchargera ni si votre application fonctionnera.
- `compare` ne voit que les conteneurs en marche. Il ne regarde ni les commandes, ni les réseaux, ni les images distantes, et laisse de côté les services à plusieurs répliques.
- Les plages de ports ne sont pas contrôlées.
- Avec un Docker distant ou Docker Desktop, les ports, les dossiers et le disque de la machine ne sont pas contrôlés.
- Docker rootless, SELinux et IPv6 ne sont testés qu'en partie.
- Les avertissements de sécurité signalent des réglages à relire. BeforeUp n'est pas un scanner de vulnérabilités.

Les rapports ne contiennent jamais les valeurs d'environnement ni les chemins de vos dossiers montés. Les détails sont dans les [notes de sécurité](SECURITY.md) (en anglais).

## Aide et contributions

Les [problèmes courants de Docker Compose](docs/common-issues.md) (en anglais) montrent des cas réels, y compris ceux que Docker résout déjà seul. Si BeforeUp vous donne un mauvais avertissement, [ouvrez un ticket](https://github.com/BreezeDelegate/beforeup/issues) avec un petit exemple, sans mot de passe ni donnée privée. Voir aussi [CONTRIBUTING.md](CONTRIBUTING.md).

[Licence MIT](LICENSE). Réalisé par [BreezeDelegate](https://github.com/BreezeDelegate) ; activité professionnelle sur [vitrine.bar](https://vitrine.bar/).
