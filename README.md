# Teachers Calls

Teachers Calls управляет медиасессиями, записью и сборкой артефактов звонка. Пользователь открывает звонок на доске или в классе Teachers. NestJS проверяет доступ к доске и допускает гостей. Клиенты подключаются к LiveKit по WebRTC.

## Режимы

| `mode` | Захват во время звонка | Результат после завершения |
| --- | --- | --- |
| `off` | Живые аудио, камеры и показ экрана | — |
| `audio` | Микрофоны и аудио опубликованного показа экрана | Исходные OGG и общий MP3 |
| `video` | Те же аудиодорожки, камеры и опубликованные экраны | Исходные OGG, общий MP3 и MP4 |

Режим фиксируется при создании комнаты. LiveKit Egress пишет дорожки в приватное S3. PostgreSQL хранит состояние, задачи захвата, очереди FFmpeg и события для Teachers. После завершения закрытие сессии и постановка обработки в очередь коммитятся одной транзакцией. В режиме видео воркер запускает сборку MP4 после завершения аудиозадачи.

## Локальный запуск

Нужны Go 1.27 или новее, Docker Compose, FFmpeg и ffprobe. Для звонков с записью нужен доступный хосту и Egress S3-совместимый бакет. `S3_EGRESS_ENDPOINT_URL` позволяет задать отдельный адрес Egress, например имя контейнера внутри Docker.

```sh
cp .env.example .env
make docker-up
make run
```

Задайте LiveKit-ключи и два разных случайных секрета `APP_CALLS_TOKEN` и `APP_CALLS_WEBHOOK_TOKEN` в Go и Teachers API. `APP_CALLS_ORIGIN` указывает на Go, `APP_CALLS_WEBHOOK_URL` — на `/api/v1/internal/calls/events` в NestJS. В локальном стенде `LIVEKIT_WS_URL=ws://127.0.0.1:8080` ведёт к Go, `LIVEKIT_API_URL=http://127.0.0.1:7880` — к SFU. Добавьте origin браузера в `CORS_ORIGINS`. В K3s межсервисные запросы идут через внутренние Service, браузеры используют WSS через Go. Оставьте порт сигналинга SFU 7880 внутренним и задайте `room.auto_create: false`.

### HTTP между сервисами

| Метод и путь | Назначение |
| --- | --- |
| `PUT /api/v1/calls/{id}` | Идемпотентно создать медиакомнату с `{ "mode": "audio" }` |
| `POST /api/v1/calls/{id}/join` | Выдать `{ token, url }` для `{ identity, name }`, проверенных Teachers |
| `DELETE /api/v1/calls/{id}` | Закрыть медиакомнату и завершить сессию |
| `GET /api/v1/calls/{id}/files/{fileId}` | Передать файл из приватного S3 с поддержкой Range |
| `GET /api/v1/calls/{id}/files/{fileId}/audio-sources` | Передать состав общего MP3, смещения и длительности дорожек из плана сборки, тип источника и идентификатор издателя для расшифровки |
| `PUT /api/v1/calls/:id/recording` | Изменить режим записи и вернуть его версию |
| `POST /api/v1/media/webhook` | Принять подписанные события LiveKit |

Teachers авторизует служебные запросы и доставку событий заголовком `Authorization: Bearer …`. PostgreSQL сохраняет смену режима и завершение звонка в outbox. Событие `archive` передаёт время звонка и участников LiveKit. Событие `artifact` публикует готовый файл, а `render` сообщает о сбое, отсутствии файла или повторной постановке в очередь. Go повторяет доставку до подтверждения NestJS.

### Проверка и нагрузка

```sh
make test
go vet ./...
node scripts/benchmark-calls.mjs 30
node scripts/benchmark-calls.mjs 10x5
node scripts/benchmark-calls.mjs audio
```

Для нагрузки на отдельный локальный LiveKit передайте `LIVEKIT_URL`, `LIVEKIT_API_KEY` и `LIVEKIT_API_SECRET` в окружении. Имена контейнеров для `docker stats` задаёт `CALLS_BENCH_CONTAINERS`. Профиль `30` распределяет 30 клиентов на 15 издателей и 15 зрителей. `10x5` запускает в каждой комнате трёх издателей и двух зрителей. Профили `audio` и `video` дополнительно используют официальный файл `AutoTrackEgress` с адресом тестового S3 из `CALLS_BENCH_TRACK_EGRESS_FILE`. Эти замеры создают отдельные комнаты SFU. Для сквозной проверки авторизованных звонков, архива и переключения записи используйте сценарии Teachers `apps/web/test/calls/smoke.mjs`.

При разделении ролей запустите HTTP-сервис с `RECORDING_INPROCESS_WORKERS_ENABLED=false` и отдельный `teachers-calls -worker` с теми же PostgreSQL и S3. Контейнер собирается через `docker build -f deploy/Dockerfile .`.

## Бета и прод

GitHub Actions публикует образы в GHCR и выпускает `develop` на бету, `main` на прод в K3s Listolet. [Манифесты и настройка](deploy/DEPLOY_K3S.md)
