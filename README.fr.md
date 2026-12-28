<img src="assets/readme-banner.webp" alt="BeforeUp" width="100%">

[English](README.md)

**Voir ce que `docker compose up` va faire avant de le lancer : ce qui change, pourquoi, et ce que vous perdriez.**

![BeforeUp dans un terminal](assets/demo.gif)

Vous modifiez un fichier Compose, vous lancez `docker compose up -d`, et des conteneurs sont recréés. Compose ne dit pas pourquoi. Il ne dit pas non plus que le nouveau volume de la base est vide, ni que les photos envoyées dans le conteneur ont disparu.

BeforeUp vous le dit avant :

```text
$ beforeup
docker compose up would do this for shop:

  ~ app    will be recreated
      environment  API_URL changed
  = cache  stays as it is
  ~ db     will be recreated
      volumes      /var/lib/postgresql/data: volume shop_pgdata -> shop_db-data

WARNING  app: 3 files written inside the container will be lost: /app/uploads (3).
         To keep them, copy them out with docker cp, then mount a volume there.
WARNING  db: /var/lib/postgresql/data will use volume shop_db-data instead. The new container will not see the current files.
         The old data stays on the machine. Copy it over if the service needs it.

2 to recreate, 1 unchanged. 2 warnings. Nothing was changed.
```

Il trouve aussi ce qui ferait échouer `up` : un port déjà pris et par qui, un réseau externe absent, un nom de conteneur déjà utilisé, un dossier manquant.

Il ne fait que lire. Il ne démarre, n'arrête, ne télécharge, ne construit et ne supprime rien, et n'affiche jamais la valeur de vos variables. Ses messages sont en anglais.

## Installer

**Linux** (amd64 ou arm64) :

```sh
curl -fsSL https://raw.githubusercontent.com/BreezeDelegate/beforeup/main/install.sh | sh
```

Le [script](install.sh) télécharge la dernière version, vérifie sa somme de contrôle et place un seul fichier dans `~/.local/bin`. Il existe aussi des paquets `.deb`.

**Windows** avec Docker Desktop : téléchargez le zip de la [dernière version](https://github.com/BreezeDelegate/beforeup/releases/latest) et placez `beforeup.exe` dans un dossier de votre `PATH`.

**Depuis les sources**, avec Go 1.24 ou plus récent : `go install github.com/BreezeDelegate/beforeup@latest`

Il faut Docker Compose 2.20 ou plus récent.

## Utiliser

Lancez-le dans le dossier de votre projet. Les options sont celles de Docker Compose :

```sh
beforeup
beforeup -f compose.yaml -f prod.yaml --env-file prod.env --profile debug
```

Pour ne déployer que si rien ne bloque :

```sh
beforeup && docker compose up -d
```

`beforeup check` regarde seulement le fichier et la machine, et ajoute des conseils sur les réglages risqués comme le mode privilégié. `--format json` sert aux scripts, `--strict` s'arrête aussi sur les avertissements. Voir [tous les messages](docs/findings.md) et [l'usage dans un pipeline](docs/ci.md), en anglais.

## Et `docker compose up --dry-run` ?

Cette commande liste ce que Compose ferait, et elle est utile. Pour l'exemple ci-dessus, elle affiche `Container shop-db-1 Recreate`, sans raison et sans un mot sur le volume vide. BeforeUp répond à ces deux questions.

## Peut-on s'y fier ?

BeforeUp ne devine pas si un conteneur est à jour : il demande à Compose l'empreinte que Compose utilise lui-même. Un [script de test](tests/oracle.py) compare ensuite ses réponses au vrai `docker compose up` dans 68 situations. La page [How it was tested](docs/testing.md) donne les versions, les systèmes et les limites connues.

S'il se trompe sur votre projet, [ouvrez un ticket](https://github.com/BreezeDelegate/beforeup/issues) avec un petit exemple, sans mot de passe.

[Licence MIT](LICENSE)
