# Teachers Calls в K3s

| Ветка | GitHub Environment | Namespace Go | Namespace Teachers | База | Бакет | Сигналинг |
| --- | --- | --- | --- | --- | --- | --- |
| `develop` | `beta` | `conference-beta` | `teachers-beta` | `conference_beta` | `conference-beta-recordings` | `wss://calls-beta.listolet.ru` |
| `main` | `production` | `conference` | `teachers` | `conference` | `conference-recordings` | `wss://calls.listolet.ru` |

Оба окружения используют PostgreSQL, Redis и MinIO из namespace `platform`. LiveKit и Egress запущены по одной реплике в `teachers-media`. LiveKit использует отдельную логическую БД Redis 3. Бета и прод разделяют пропускную способность медиасервера и Egress. В каждом окружении один Go API и один воркер FFmpeg; миграции, архив и очередь используют только его базу и бакет.

Teachers ходит к `conference-api` по ClusterIP. Go возвращает события и проверяет участников через соответствующий `teachers-http`. У каждой пары два отдельных bearer-токена. Общий LiveKit использует один ключ для подписания событий и обновления токенов переподключения. Он передаёт события обоим Go API. Получатель берёт только комнаты своего окружения, в том числе в событиях записи и при перепроверке прав. Браузер подключается через `/rtc` Go API по WSS. Порт 7880 LiveKit доступен внутри кластера. Для медиатрафика нода принимает TCP 7881 и UDP 7882. [Порты LiveKit](https://docs.livekit.io/transport/self-hosting/ports-firewall/)

## Первичная настройка

1. Убедитесь, что оба домена сигналинга ведут на Traefik, у него есть ACME resolver `letsencrypt`, а TCP 7881 и UDP 7882 доступны на публичном IPv4 медиа-ноды.
2. Скопируйте файлы из [deploy/k3s](k3s/) в каталог `/opt/platform/apps/conference`, принадлежащий root. Выполните `/opt/platform/apps/conference/bootstrap.sh <имя-ноды> <публичный-IPv4>` от root. Скрипт создаёт базы, приватные бакеты, сервисные учётные записи, Secrets и общий медиастек. Повторный запуск сохраняет сгенерированные ключи.
3. Создайте системных пользователей `release-conference-beta` и `release-conference` с shell `/bin/bash`. В каждом `authorized_keys` установите свой ключ с префиксом `restrict,command="/opt/platform/apps/conference/ssh-command.sh"`. Через `visudo` установите точные разрешения:

   ```sudoers
   release-conference-beta ALL=(root) NOPASSWD: /opt/platform/apps/conference/release.sh beta
   release-conference ALL=(root) NOPASSWD: /opt/platform/apps/conference/release.sh production
   ```

4. Заполните в GitHub Environments `beta` и `production` переменные `DEPLOY_HOST` и `DEPLOY_KNOWN_HOSTS` с проверенным публичным ключом SSH-хоста и секрет `DEPLOY_SSH_KEY` с приватным ключом своего пользователя. Ограничьте среды ветками из таблицы.
5. Сначала выпустите Go в нужное окружение. Затем выпустите Teachers API с поддержкой внутреннего адреса Go. Манифест `teachers-http` читает созданный скриптом Secret `teachers-calls`. [Репозиторий инфраструктуры](https://github.com/drozdovel/infra/tree/main/apps/teachers)

## Выпуск и диагностика

Workflow [Verify and release](../.github/workflows/release.yml) запускает Go-тесты и vet, публикует образ Linux amd64 в GHCR и вызывает ограниченную SSH-команду окружения. Скрипт выпуска применяет миграции отдельным Job, ждёт готовности API и воркера и проверяет HTTPS. Чтобы выпустить повторно, запустите workflow для ветки окружения. Изменения серверных манифестов и скриптов устанавливаются в `/opt/platform/apps/conference` перед выпуском.

```sh
k3s kubectl -n conference-beta get deploy,pod,job,ingress
k3s kubectl -n conference get deploy,pod,job,ingress
k3s kubectl -n teachers-media get deploy,pod
```

При смене IP или Redis-пароля повторно запустите bootstrap. Изменение конфигурации перезапустит затронутые Deployment. Перезапуск общего LiveKit завершает звонки обоих окружений. Перед изменением общего медиастека дождитесь завершения активных звонков и записей.
