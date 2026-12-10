# Teachers Calls в K3s

| Ветка | GitHub Environment | Namespace Go | Namespace Teachers | База | Бакет | Сигналинг |
| --- | --- | --- | --- | --- | --- | --- |
| `develop` | `beta` | `conference-beta` | `teachers-beta` | `conference_beta` | `conference-beta-recordings` | `wss://calls-beta.listolet.ru` |
| `main` | `production` | `conference` | `teachers` | `conference` | `conference-recordings` | `wss://calls.listolet.ru` |

PostgreSQL и MinIO находятся в namespace `platform`. Каждое окружение имеет собственные БД, бакет, LiveKit, Egress и Redis. Медиастек продакшена находится в `teachers-media`, беты — в `teachers-media-beta`. У каждого LiveKit свой ключ и один получатель подписанных событий. NetworkPolicy открывает порт сигналинга 7880 только API соответствующего окружения и своему Egress.

Teachers обращается к `conference-api` по ClusterIP. Go доставляет события в `/internal/v1/calls/events` своего Teachers Service. Клиенты подключаются по WSS через `/rtc` Go API. Для медиа прод использует TCP 7881 и UDP 7882, бета — TCP 7883 и UDP 7884. [Порты LiveKit](https://docs.livekit.io/transport/self-hosting/ports-firewall/)

## Первичная настройка

1. Убедитесь, что оба домена сигналинга ведут на Traefik, у него есть ACME resolver `letsencrypt`, а TCP 7881 и 7883 и UDP 7882 и 7884 доступны на публичном IPv4 медиа-ноды.
2. Скопируйте файлы из [deploy/k3s](k3s/) в каталог `/opt/platform/apps/conference`, принадлежащий root. Выполните `/opt/platform/apps/conference/bootstrap.sh <имя-ноды> <публичный-IPv4>` от root. Скрипт создаёт базы, приватные бакеты, сервисные учётные записи, Secrets и два медиастека. Повторный запуск сохраняет ключи. Для одного окружения передайте третьим аргументом `beta` или `production`.
3. Создайте системных пользователей `release-conference-beta` и `release-conference` с shell `/bin/bash`. В каждом `authorized_keys` установите свой ключ с префиксом `restrict,command="/opt/platform/apps/conference/ssh-command.sh"`. Через `visudo` установите точные разрешения:

   ```sudoers
   release-conference-beta ALL=(root) NOPASSWD: /opt/platform/apps/conference/release.sh beta
   release-conference ALL=(root) NOPASSWD: /opt/platform/apps/conference/release.sh production
   ```

4. Заполните в GitHub Environments `beta` и `production` переменные `DEPLOY_HOST` и `DEPLOY_KNOWN_HOSTS` с проверенным публичным ключом SSH-хоста и секрет `DEPLOY_SSH_KEY` с приватным ключом своего пользователя. Ограничьте среды ветками из таблицы.
5. Выпустите Teachers API с внутренним маршрутом событий, затем Go. Манифест `teachers-http` читает созданный скриптом Secret `teachers-calls`. [Репозиторий инфраструктуры](https://github.com/drozdovel/infra/tree/main/apps/teachers)

## Выпуск и диагностика

Workflow [Verify and release](../.github/workflows/release.yml) запускает Go-тесты и vet, публикует образ Linux amd64 в GHCR и вызывает ограниченную SSH-команду окружения. Скрипт выпуска применяет миграции отдельным Job, ждёт готовности API и воркера и проверяет HTTPS. Чтобы выпустить повторно, запустите workflow для ветки окружения. Изменения серверных манифестов и скриптов устанавливаются в `/opt/platform/apps/conference` перед выпуском.

```sh
k3s kubectl -n conference-beta get deploy,pod,job,ingress
k3s kubectl -n conference get deploy,pod,job,ingress
k3s kubectl -n teachers-media get deploy,pod
k3s kubectl -n teachers-media-beta get deploy,pod
```

При смене публичного IP повторно запустите bootstrap для затронутого окружения. Изменение конфигурации может перезапустить LiveKit. Планируйте его после окончания звонков и записей.

## Переход с общего медиастека

1. Установите новые файлы выпуска. Откройте медиа-порты беты на выбранной ноде. Запланируйте окно для каждого окружения после завершения звонков и захвата.
2. Обновляйте сначала бету. Выпустите Teachers API с внутренним маршрутом событий. Запустите обновлённый bootstrap с аргументом `beta`, а затем выпустите новый Conference. Bootstrap выделяет собственные LiveKit, Redis и Egress, меняет пароль прежней роли-владельца БД и передаёт этот пароль только Job миграций. Прежняя реплика может терять соединения до окончания выпуска.
3. Проверьте доставку событий, реконнект и запись на изолированном стенде. Продакшен переведите согласованно тем же порядком с аргументом `production`. Bootstrap создаёт новый ключ LiveKit и убирает бету из NetworkPolicy и получателей вебхуков продакшена.
4. Ограничьте доступ к прежним секретам и удалите неиспользуемый `livekit-credentials` после проверки перехода. Учитывайте резервные копии со старыми ключами или открытыми паролями комнат. Образ старого Conference нельзя использовать после миграции 021 без восстановления совместимой схемы.

Для нового Teachers API заранее подготовьте ключ шифрования ссылок и Secret HTTP-реплик по руководству Teachers. Дождитесь обновления всех HTTP-реплик Teachers перед выпуском Go с новым адресом. До переключения старый Go продолжает доставлять события и проверять допуск участников по прежнему адресу при прямом подключении к Service Teachers. Новый Go использует `/internal/v1/calls/events`.
