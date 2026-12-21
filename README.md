# trip-service

Сервис поездок TripGo. Лабораторная работа 5 добавляет устойчивость вызовов и Transactional Outbox.

Сервис создаёт, возвращает и завершает поездки по HTTP и gRPC, сохраняет координаты
и отдаёт маршрут. В Kafka принимает команды создания и публикует события завершения.
Внутри код разложен по слоям с зависимостями, направленными внутрь, покрыт unit- и
интеграционными тестами, проходит `golangci-lint` и отдаёт логи, метрики и трейсы через
OpenTelemetry. По одному запросу видно запись в логе, трейс в Jaeger и точку на графике в Grafana.

## Требования

- Go 1.26+ (версия из `go.mod`; `oapi-codegen`, `goose`, `mockgen` ставятся в модуль и запускаются через `go tool`)
- `tripgoctl` — утилита курса для локального окружения
- `golangci-lint` v2 — отдельным бинарём, нужен для `make lint`
- Для `make generate` нужны `protoc` и стандартные proto-файлы. В Ubuntu это
  пакеты `protobuf-compiler` и `libprotobuf-dev`. Если стандартные proto лежат вне
  `/usr/include`, передайте путь через `make generate PROTOC_INCLUDE=/path/to/include`.
- Для ручных проверок gRPC и Kafka используйте `grpcurl` и `rpk` или Redpanda Console.

## Запуск

```bash
tripgoctl cluster start
tripgoctl environment start
tripgoctl connect
make migrate
make run
```

Makefile читает переменные из `.env.example`, а затем из `.env` поверх него. `.env`
создаёт `tripgoctl` при каждом `environment start`. Из него берутся адреса БД, коллектора
Push Service и Kafka. Интервалы опроса, число воркеров и размер очереди заданы в `.env.example`.
Если запускать бинарь мимо `make`, экспортируйте оба файла по очереди: сначала
`.env.example`, потом `.env`.

## Опрос устаревших поездок

Сканер → очередь → воркеры → Push Service.

Сканер через `POSITION_CHECK_INTERVAL` (по умолчанию `30s`) выбирает из PostgreSQL
активные поездки, по которым прошло больше `POSITION_STALE_AFTER` (по умолчанию
`60s`) с последней координаты или начала поездки. Запрос отдаёт первыми поездки,
которые дольше ждут координату. Частичный индекс из миграции `00004` хранит время
последней координаты или начала только для активных поездок.

В канале ждёт до `POSITION_QUEUE_SIZE` задач (по умолчанию `100`), запросы
выполняют `POSITION_WORKERS` воркеров (по умолчанию `4`). При заполнении
сканер регистрирует `dropped`, пишет предупреждение и продолжает обход. Если
поездка всё ещё подходит для опроса, она снова попадёт в выборку на следующем тике.
Поездка, которая уже ждёт или обрабатывается, второй раз не ставится. Успешно
сохранённая координата отменяет ожидающую задачу.

Воркер вызывает `tripgo.push.v1.PushService/SendPush` по адресу из `PUSH_GRPC_ADDR`
с таймаутом `PUSH_REQUEST_TIMEOUT` (по умолчанию `1s`). Все воркеры
переиспользуют одно gRPC-соединение. Гейтвей работает по gRPC, код ответа виден
в логе отказа и в метрике `rpc.client.duration`.

## Цели Makefile

| Цель | Что делает |
|---|---|
| `make run` | запуск сервиса |
| `make build` | сборка в `bin/trip-service`, версия из `git describe` попадает в `service.version` |
| `make migrate` | накатить все миграции |
| `make migrate-down` | откатить одну последнюю миграцию |
| `make migrate-reset` | откатить все миграции |
| `make generate` | OpenAPI, protobuf и моки. Go-плагины protoc собираются из версий в `go.mod` |
| `make test` | unit-тесты с `-race`, в конце печатает покрытие `usecase` + `domain` |
| `make test-integration` | тесты с тегом `integration` на реальных PostgreSQL и Redpanda |
| `make lint` | `golangci-lint` с конфигом `.golangci.yml` |

## Тесты

```bash
make test
tripgoctl environment start && make migrate
make test-integration
```

- Unit-тестам (`make test`) достаточно локального процесса. Внешние зависимости заменены
  моками `gomock` и локальными тестовыми серверами. Моки генерируются `mockgen` через `//go:generate` в `contract.go`
  и лежат в `mocks_test.go` рядом с кодом.
- Интеграционные тесты помечены `//go:build integration` и работают с базой из
  `tripgoctl environment start`, адрес берут из `DATABASE_URL`. Каждый тест создаёт
  свои поездки со случайными `id` и удаляет их в `t.Cleanup`, поэтому тесты не мешают
  друг другу и проходят при повторном запуске (`-count=2`).
- Интеграционный тест Kafka использует адрес из `BROKER_BROKERS` и собственные
  временные топики, чтобы одновременно проверить создание, повтор и сообщение после DLQ.
- Покрытие считается по `internal/usecase/...` и `internal/domain/...` (`-coverpkg`),
  итоговая цифра печатается в конце `make test`.

Обязательные сценарии и где они проверяются:

| Сценарий | Тест |
|---|---|
| создание поездки — успех | `usecase/trip/create`, `http/trip/create`, `http/router` |
| занятый водитель → `ErrDriverBusy` → `409` | `usecase/trip/create`, `http/trip/create`, `repository/trip` (`Create_DriverBusy`) |
| завершение активной поездки | `domain/trip` (`Finish`), `usecase/trip/finish`, `http/trip/finish` |
| завершение завершённой → `ErrTripCompleted` → `409` | `domain/trip`, `usecase/trip/finish`, `http/trip/finish` |
| получение несуществующей → `404` | `usecase/trip/get`, `http/trip/get`, `repository/trip` |
| невалидное тело → `400 invalid_request` | `http/trip/create` (`InvalidBody`), `http/router` (невалидный `tripId`) |
| ошибка репозитория → `500` без деталей в теле | `http/trip/*` (`repository error`), `http/domainerror` |
| `INSERT` в двух таблицах откатывается целиком | `infra/postgres/transaction` (`RollbackOnSecondInsertError`) |
| два параллельных `finish` → один `200`, один `409` | `repository/trip` (`Finish_Concurrent`) |
| пять RPC и protobuf-конвертация | `grpc/trip/...` |
| ключ, тело, заголовки события и результат публикации | `infra/kafka` |
| валидная команда, повтор, DLQ и коммит offsets в реальном брокере | `consumer/tripcommands` |

## Переменные окружения

Пример значений лежит в `.env.example`. Сервис падает на старте с ошибкой, в которой
названа переменная, если:

- обязательная переменная не задана или не разбирается в нужный тип;
- любой таймаут (`HTTP_*_TIMEOUT`, `SHUTDOWN_TIMEOUT`, `DATABASE_*_TIMEOUT`,
  `DATABASE_MAX_CONN_LIFETIME`) не больше нуля;
- `DATABASE_MAX_CONNS <= 0`, `DATABASE_MIN_CONNS < 0` или `DATABASE_MIN_CONNS > DATABASE_MAX_CONNS`;
- `HTTP_ADDR` или `DATABASE_URL` пустые;
- `LOG_LEVEL` не из `debug`, `info`, `warn`, `error`.

| Переменная | Назначение |
|---|---|
| `HTTP_ADDR` | адрес HTTP-сервера |
| `GRPC_ADDR` | адрес gRPC TripService, по умолчанию `:9091` |
| `HTTP_READ_TIMEOUT` | таймаут чтения запроса целиком |
| `HTTP_READ_HEADER_TIMEOUT` | таймаут чтения заголовков |
| `HTTP_WRITE_TIMEOUT` | таймаут записи ответа |
| `HTTP_IDLE_TIMEOUT` | таймаут простоя keep-alive соединения |
| `SHUTDOWN_TIMEOUT` | общий бюджет на остановку транспортов, фоновых задач и зависимостей |
| `LOG_LEVEL` | уровень логов `slog` |
| `DATABASE_URL` | строка подключения к PostgreSQL |
| `DATABASE_MAX_CONNS`, `DATABASE_MIN_CONNS` | размер пула |
| `DATABASE_MAX_CONN_LIFETIME` | время жизни соединения в пуле |
| `DATABASE_CONNECT_TIMEOUT` | таймаут подключения, Ping на старте и в `/ready` |
| `DATABASE_QUERY_TIMEOUT` | таймаут одного запроса в БД |
| `DATABASE_TRANSACTION_TIMEOUT` | общий бюджет от ожидания соединения до коммита транзакции |
| `POSITION_CHECK_INTERVAL` | как часто проверять поездки, по умолчанию `30s` |
| `POSITION_STALE_AFTER` | после какого времени без координат поездка подходит для опроса, по умолчанию `60s` |
| `POSITION_WORKERS` | число обработчиков запросов координат, по умолчанию `4` |
| `POSITION_QUEUE_SIZE` | сколько задач может ждать обработки, по умолчанию `100` |
| `PUSH_GRPC_ADDR` | адрес gRPC Push Service из `.env` |
| `PUSH_REQUEST_TIMEOUT` | лимит времени на запрос координаты, по умолчанию `1s` |
| `BROKER_BROKERS` | адреса брокеров через запятую из `.env` |
| `BROKER_REQUEST_TIMEOUT` | бюджет операций брокера, по умолчанию `3s` |
| `TRIP_EVENTS_TOPIC` | топик событий, `trip.events.v1` |
| `TRIP_COMMANDS_TOPIC` | топик команд, `trip.commands.v1` |
| `TRIP_COMMANDS_DLQ_TOPIC` | топик необработанных команд, `trip.commands.v1.dlq` |
| `CONSUMER_GROUP` | группа Kafka, `trip-service` |
| `OTEL_SERVICE_NAME` | `service.name` в телеметрии и поле `service` в логах, по умолчанию `trip-service` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | адрес коллектора, приходит из `.env` |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `grpc` или `http/protobuf` |
| `OTEL_TRACES_SAMPLER` | сэмплер трейсов, локально `parentbased_always_on` |
| `OTEL_RESOURCE_ATTRIBUTES` | `service.namespace=tripgo,deployment.environment=local` |
| `OTEL_METRIC_EXPORT_INTERVAL` | период отправки метрик в коллектор, мс |

`HTTP_*_TIMEOUT` добавлены сверх базового набора курса: conventions запрещают хардкодить
таймауты. `OTEL_*` — стандартные переменные OpenTelemetry SDK, их читает сам SDK
(`autoexport`, `resource.WithFromEnv`), своих имён не заводили.

## API

| Метод | Путь | Ответы |
|---|---|---|
| POST | `/api/v1/trips` | 201, 400, 409, 500 |
| GET | `/api/v1/trips/{tripId}` | 200, 400, 404, 500 |
| POST | `/api/v1/trips/{tripId}/finish` | 200, 400, 404, 409, 500 |
| POST | `/api/v1/trips/{tripId}/positions` | 201, 400, 404, 409, 500 |
| GET | `/api/v1/trips/{tripId}/positions` | 200, 400, 404, 500 |
| GET | `/health` | 200 |
| GET | `/ready` | 200, 503 |

Ошибки — RFC 9457, `application/problem+json`, клиент разбирает поле `code`:
`invalid_request`, `trip_not_found`, `trip_completed`, `driver_busy`, `internal_error`.

### gRPC

Сервис `tripgo.trip.v1.TripService` доступен на `GRPC_ADDR`. Включены gRPC health
и reflection. Все операции используют те же сценарии, что и HTTP.

| Метод | Операция |
|---|---|
| `CreateTrip` | Создать поездку |
| `GetTrip` | Получить поездку по ID |
| `FinishTrip` | Завершить активную поездку |
| `AddPosition` | Добавить координату к активной поездке |
| `ListPositions` | Получить все координаты поездки по времени фиксации |

Маршрут возвращается целиком, как в HTTP. Номера полей фильтрации из заготовки
`ListPositionsRequest` зарезервированы. Цена и координаты в запросе требуют явного
присутствия, в том числе когда клиент передаёт ноль.

| Ошибка | gRPC | HTTP |
|---|---|---|
| Валидация | `INVALID_ARGUMENT` | `400` |
| Поездка отсутствует | `NOT_FOUND` | `404` |
| Поездка завершена | `FAILED_PRECONDITION` | `409` |
| Водитель занят | `ALREADY_EXISTS` | `409` |
| Внутренняя ошибка | `INTERNAL` | `500` |

```bash
grpcurl -plaintext localhost:9091 list
grpcurl -plaintext -d '{}' localhost:9091 grpc.health.v1.Health/Check
grpcurl -plaintext -d "{\"trip_id\":\"$TRIP_ID\"}" localhost:9091 tripgo.trip.v1.TripService/GetTrip
```

### Kafka

| Топик | Ключ | Заголовки |
|---|---|---|
| `trip.events.v1` | `trip_id` | `event_type`, `event_id`, `content-type: application/json` |
| `trip.commands.v1` | `driver_id` | `content-type: application/json` |
| `trip.commands.v1.dlq` | исходный ключ | исходные заголовки плюс `dlq.reason`, `dlq.error`, `dlq.original_topic`, `dlq.original_partition`, `dlq.original_offset`, `dlq.occurred_at` |

`trip.completed` отправляет фоновый publisher из `outbox_events` после коммита завершения поездки. UUID события совпадает в таблице, теле и заголовке.

Группа `trip-service` обрабатывает записи последовательно в каждой партиции и
параллельно между партициями. PostgreSQL вставляет `command_id` в
`processed_commands` через `ON CONFLICT DO NOTHING`. Поездка создаётся только
при вставке новой команды. Команда, поездка и её история сохраняются в одной
транзакции. Повтор обрабатывается как `duplicate`. Новый ID команды с занятым
водителем отправляется в DLQ.

После коммита БД, распознанного повтора или подтверждения публикации в DLQ consumer
коммитит позицию следующего сообщения. В DLQ сохраняются исходные байты, ключ
и заголовки, а запись об отправке идёт на уровне `Error`. При сбое публикации
в DLQ или коммита consumer повторяет только эту операцию Kafka. Обработка
команды выполняется один раз за доставку. Затронутая партиция продолжает чтение
после подтверждения, остальные партиции работают независимо. При новом назначении
чтение возобновляется с последнего подтверждённого offset. У Kafka доставка
at-least-once. Inbox защищает поездки при повторе, в DLQ возможны дубли.

В Redpanda Console опубликуйте одну корректную команду, повтор с тем же `command_id`
и битый JSON. Затем проверьте DLQ и лаг группы. Адрес Console и команды выдаёт
`tripgoctl connect`.

```bash
curl -sS -X POST "localhost:8080/api/v1/trips/$TRIP_ID/finish"
rpk topic consume trip.events.v1 --num 1 --brokers "$BROKER_BROKERS"
rpk topic consume trip.commands.v1.dlq --num 1 --brokers "$BROKER_BROKERS"
rpk group describe trip-service --brokers "$BROKER_BROKERS"
```

## Архитектура

### Слои

```
cmd/service/main.go          читает конфиг, зовёт container.New, запускает сервер, ждёт сигнала
internal/
  config/                    разбор и валидация env
  container/                 единственное место сборки: pgxpool.New, репозитории, usecase, хендлеры
  domain/trip/               Trip, Position, переход Finish, валидация, доменные ошибки
  model/                     входные структуры между транспортом и usecase
  usecase/
    trip/{create,get,finish}/         создание, чтение и завершение поездки
    position/{create,list}/           сохранение координаты и чтение маршрута
  http/
    trip/{create,get,finish}/         ручки поездок
    position/{create,list}/           ручки координат; общий convert.go
    requestbody/                     проверка допустимых ключей JSON
    health/                           /health и /ready
    domainerror/                      единый маппинг «ошибка → Problem»
    middleware/                       Recover, Tracing, Logging, Metrics
    router/                           chi + сгенерированный ServerInterface
  repository/trip/           поездки, координаты, выборка устаревших; pgx + squirrel
  worker/positions/          сканер, ограниченная очередь, фиксированный пул воркеров
  grpc/                      TripService, конвертация protobuf, interceptors и health
  gateway/push/              gRPC-клиент Push Service
  consumer/tripcommands/     JSON-команды создания поездок и отправка в DLQ
  infra/
    kafka/                   публикация событий, партиции consumer group и лаг
    postgres/                пул pgx с otelpgx
      transaction/           менеджер транзакций
    telemetry/               OTel SDK, slog с trace_id/span_id, бизнес-метрики
  generated/                 код по OpenAPI (пакет api)
migrations/
```

Кто от кого зависит:

```
            ┌──────────── container ────────────┐
            ▼                 ▼                 ▼
          http ──────────► usecase ◄────── repository ──► infra/postgres
            │                 │                 │
            └──────► model, domain ◄────────────┘
```

- `domain` не импортирует никого из сервиса и ничего инфраструктурного.
- `usecase` знает только `domain`, `model` и собственные интерфейсы. Ни `pgx`, ни `net/http`.
- `http` знает `usecase` только через свои интерфейсы, плюс `domain` (для маппинга ошибок)
  и `generated`. В `repository` и `infra` не ходит.
- `repository` знает `domain` и `infra/postgres/transaction` (достаёт транзакцию из контекста).
- `worker/positions` получает источник поездок и Push-гейтвей через свои интерфейсы.
- Все зависимости собираются в `container`.

Правила закреплены `depguard` в `.golangci.yml`: нарушение ломает `make lint`, а не
только договорённость. Дополнительно можно проверить так:

```bash
go list -deps ./internal/domain/... | grep -E 'jackc/pgx|go-chi|net/http' && echo "НАРУШЕНИЕ"
```

### Где объявлены интерфейсы и почему там

Интерфейсы объявляет потребитель, в `contract.go` своего пакета, неэкспортируемыми:

- `usecase/trip/create` объявляет `tripRepository` (`Create`, `AddStatusHistory`),
  `txManager` и `tripEvents`; `usecase/trip/finish` — свой `tripRepository`
  (`GetByIDForUpdate`, `Save`, `AddStatusHistory`); `usecase/trip/get` — `GetByID`.
- `http/trip/*` объявляют интерфейс своего usecase (`tripCreator`, `tripGetter`,
  `tripFinisher`), `http/health` — `pinger`.
- `usecase/position/create` объявляет репозиторий, менеджер транзакций, отмену
  ожидающей задачи и событие сохранения. `usecase/position/list` — чтение поездки и точек.
- `worker/positions` объявляет `staleTripSource`, `pushGateway`, тикер и события очереди и воркеров.

Так каждый пакет описывает ровно то, что ему нужно: интерфейсы получаются узкими,
мок на них маленький, а `repository/trip.Repository` удовлетворяет нужным
интерфейсам. gRPC-обработчики объявляют интерфейсы тех же сценариев, которые
вызываются из HTTP. Kafka-обработчик вызывает `CreateFromCommand`, который
переиспользует доменную проверку и запись истории из сценария создания поездки.

### Ошибки

- Доменные ошибки (`ErrTripNotFound`, `ErrTripCompleted`, `ErrDriverBusy`) и тип
  `ValidationError` с полем и описанием лежат в `domain/trip/errors.go`.
- Репозиторий переводит `pgx.ErrNoRows` в `ErrTripNotFound`, а `23505` по индексу
  `idx_one_active_trip_per_driver` — в `ErrDriverBusy`. Остальные ошибки оборачиваются
  с названием операции (`create trip: add status history: ...`).
- Хендлер передаёт ошибку в `domainerror.Write`, не разбирая её. `switch` по
  `errors.Is`/`errors.As` написан один раз, в `domainerror.Problem`.
- Для `5xx` тело содержит только `code=internal_error`. Сама ошибка попадает в спан
  (`RecordError`, `codes.Error`, `error.type`) и в лог запроса: `domainerror` кладёт её
  в слот контекста, а middleware логирования достаёт и пишет в запись уровня `Error`.
  Так одна ошибка логируется один раз — там, где запрос завершился.

### Отступления от раскладки из задания

- `cmd/service/` вместо `cmd/trip-service/` из `conventions.md` — так в целевой
  структуре работы 2.
- Код OpenAPI лежит в `internal/generated/`, как в целевой структуре. Сюда же его
  кладёт `make generate`, а правила `depguard` для домена и usecase ссылаются на этот путь.

## Observability

Сервис пишет метрики и трейсы через OpenTelemetry SDK и отправляет их по OTLP в коллектор,
который раскладывает их в Prometheus и Jaeger. В коде нет ни Prometheus, ни Jaeger.
Если коллектор недоступен, ошибки экспорта уходят в лог `Warn`, а сервис отвечает штатно.

Атрибуты ресурса: `service.name=trip-service`, `service.version` (из сборки),
`service.namespace=tripgo`, `deployment.environment=local`.

### Middleware

```
Tracing → Logging → Recover → Metrics → роутер
```

- **Recover** ловит панику и до отправки ответа может вернуть `500 internal_error`.
  Ошибка и стек попадают в итоговый лог. `http.ErrAbortHandler` пробрасывается дальше.
- **Tracing** — `otelhttp`, корневой спан на запрос. После роутинга спан переименовывается
  в `{method} {route}` (`POST /api/v1/trips`) и получает `http.route` с шаблоном.
  Собственные метрики `otelhttp` отключены, чтобы не дублировать наши.
- **Logging** — одна запись `request handled` на запрос, когда ответ готов: `method`,
  `route` (шаблон), `status`, `duration_ms`. `Info` для `2xx`/`4xx`, `Error` для `5xx`.
  Тела запроса и ответа не логируются.
- **Metrics** оборачивает весь роутер chi, включая ответы `400`, `404` и `405`.
  Перед обработкой ищет шаблон по дереву chi. Неизвестный путь получает метку
  `unmatched`, нестандартный метод — `OTHER`.

После ревью `Recover` перенесён внутрь `Tracing` и `Logging`: он получает контекст
со спаном и слотом ошибки, а внешние обёртки видят ответ `500` после восстановления.

### Метрики

| Метрика | Тип | Лейблы | Где пишется |
|---|---|---|---|
| `http.server.request.duration` | histogram, с | `http.request.method`, `http.route`, `http.response.status_code` | `middleware.NewMetrics` |
| `http.server.active_requests` | up-down counter | `http.request.method`, `http.route` | `middleware.NewMetrics` |
| `db.client.operation.duration` | histogram, с | `db.system.name`, `db.operation.name`, `db.collection.name`, `error.type` | обёртка над `otelpgx` на уровне пула |
| `tripgo.trips.created` | counter | — | `telemetry.TripEvents`, после коммита |
| `tripgo.trips.completed` | counter | — | `telemetry.TripEvents`, после коммита |
| `tripgo.trips.active` | gauge | — | Число активных поездок в PostgreSQL |
| `tripgo.positions.saved` | counter | — | После успешного сохранения точки и обновления поездки |
| `tripgo.stale_checks` | counter | `result` | Постановка в очередь (`queued`, `duplicate`, `dropped`) |
| `tripgo.position_requests.queue.size` | gauge | — | Число задач в канале |
| `tripgo.position_requests.workers.active` | gauge | — | Число занятых воркеров |
| `tripgo.position_requests` | counter | `result` | Исход задач (`success`, `error`, `cancelled`) |
| `tripgo.position_requests.duration` | histogram, с | `result` | Время вызова Push Service |
| `rpc.server.duration` | histogram, с | `rpc.method`, `rpc.grpc.status_code` | Входящий gRPC-вызов |
| `rpc.client.duration` | histogram, с | `rpc.method`, `rpc.grpc.status_code` | Исходящий gRPC-вызов |
| `messaging.publish.duration` | histogram, с | `messaging.destination.name` | Публикация в Kafka |
| `tripgo.events.published` | counter | `event_type`, `result` | Исход публикации события (`ok`, `error`) |
| `tripgo.commands.consumed` | counter | `result` | Исход команды (`ok`, `duplicate`, `dlq`) |
| `tripgo.consumer.lag` | gauge | — | Суммарная разница между концом партиций и offsets группы |

В `http.route` кладётся только шаблон (`/api/v1/trips/{tripId}`). С `tripId` каждая поездка
завела бы свою временную серию: кардинальность растёт без границ, Prometheus раздувается,
а метрика перестаёт агрегироваться по ручке. Запросы на несуществующий путь получают
`route=unmatched`.

Отдельных счётчиков бизнес-ошибок нет: `driver_busy` и `trip_not_found` видны в
`http.server.request.duration` по `http.response.status_code`.

В Prometheus имена приходят с точками, заменёнными на `_`, и суффиксами единиц:
`http_server_request_duration_seconds_bucket`, `http_server_active_requests`,
`db_client_operation_duration_seconds_bucket`, `tripgo_trips_created_total`,
`tripgo_trips_completed_total`.

### Трейсы

- HTTP- и gRPC-запросы продолжают входящий W3C TraceContext из заголовков и
  метаданных соответственно. При отсутствии контекста начинается новый трейс.
- Каждый запрос в БД — дочерний спан от `otelpgx`, подключённого как `Tracer` пула pgx.
  Обёртка добавляет имя таблицы в SQL-спан и гистограмму, а при ошибке — тип ошибки
  (SQLSTATE для ошибок PostgreSQL).
  Инструментирование на уровне пула, а не в методах репозитория: ни один запрос не
  забудут обернуть, а репозиторий не зависит от телеметрии.
- Сканер создаёт спан проверки. Спан обработки задачи имеет собственный корень
  и связан с проверкой через span link. Вызов Push Service — отдельный дочерний
  gRPC-спан; контекст передаётся через gRPC metadata.
- Ошибка `5xx` помечает спан `codes.Error` и пишет `error.type`.
- Kafka-продюсер создаёт спан `publish` и передаёт W3C TraceContext в заголовках.
  Спан `consume` продолжает полученный контекст, включая запросы к PostgreSQL.

### Логи

`log/slog`, JSON, stdout. Логгер создаётся в `container` и передаётся зависимостью,
`slog.Default()` в коде не используется. Каждая запись содержит `service`,
`trace_id` и `span_id`. Поля идентификаторов заполняются из контекста спана.
У записей вне спана идентификаторы пустые.

Бизнес-события `trip created` и `trip completed` пишет `TripEvents` после успешного
коммита, в лог попадает только `trip_id`: id пассажира и водителя — персональные данные.

### Как проверить глазами

```bash
make run
curl -sS -X POST localhost:8080/api/v1/trips -H 'content-type: application/json' -d @trip.json -i
```

- Jaeger (ссылка из `tripgoctl connect`): сервис `trip-service`, трейс `POST /api/v1/trips`,
  внутри спаны `INSERT` в `trips` и `trip_status_history`.
- Grafana: `http_server_request_duration_seconds_bucket`, `tripgo_trips_created_total`.
- Взять `trace_id` из записи `request handled` и найти по нему трейс в Jaeger.
- Остановить коллектор — сервис продолжает отвечать, в логе `Warn` об экспорте.

## Решения реализации

### Уровень изоляции: Read Committed

Задаётся явно при старте транзакции в `Do`. Инварианты держит сама база, а не изоляция:
запрет двух активных поездок — частичный уникальный индекс, от двойного завершения —
`SELECT ... FOR UPDATE`. Serializable ничего бы не добавил, но потребовал бы повторов
при serialization failure.

### Менеджер транзакций

`transaction.Manager.Do(ctx, fn)`:

- открывает транзакцию, кладёт её в `context` под приватным ключом, вызывает `fn`;
- `fn` вернула `nil` — `COMMIT`; ошибку или паника — `ROLLBACK` через `defer`, ошибка или
  паника уходят наружу;
- репозиторий на каждом вызове достаёт исполнителя из контекста: есть транзакция —
  работает через неё, нет — через пул. Вне `Do` запрос просто идёт через пул;
- вложенный `Do` видит транзакцию в контексте и не открывает вторую.

Usecase знает менеджер только через свой интерфейс `txManager`, про pgx не знает.

### Запрет двух активных поездок у водителя

```sql
CREATE UNIQUE INDEX idx_one_active_trip_per_driver ON trips (driver_id) WHERE status = 'active';
```

Из параллельных `INSERT` пройдёт один, остальные получат `23505`, которое репозиторий
превращает в `ErrDriverBusy`, а транспорт — в `409 driver_busy`. 20 параллельных создания
на одного водителя дают один `201` и 19 `409`.

### Завершение поездки при конкурентных запросах

`finish` — один `Do`: `SELECT ... FOR UPDATE`, переход `trip.Finish` в домене, `UPDATE`,
запись в журнал и в `outbox_events`. Второй параллельный запрос ждёт блокировку строки, после коммита первого
читает уже `completed`, домен возвращает `ErrTripCompleted` → `409`. `finished_at` не
перезаписывается. Проверяется интеграционным тестом `TestFinish_Concurrent`.

### Валидация тела запроса

Тело `POST /api/v1/trips` читается целиком (до 1 МБ), ключи сверяются с допустимыми по
точному совпадению на верхнем уровне и внутри точек, затем тело разбирается в структуру с
полями-указателями, чтобы отличить отсутствующее поле от законного нуля. Диапазоны
координат, `price >= 0` и непустые UUID проверяет конструктор `trip.New` в домене.
Любая ошибка — `400 invalid_request` с полем в `detail`.

### Graceful shutdown

По `SIGINT`/`SIGTERM` HTTP через `Shutdown` и gRPC через `GracefulStop`
завершают текущие вызовы в пределах одного `SHUTDOWN_TIMEOUT`. Затем останавливается publisher outbox, consumer
перестаёт читать команды и дорабатывает начатые, сканер прекращает обходы,
а воркеры разбирают очередь. После этого закрываются Kafka, Push Service,
пул БД и телеметрия.
Если бюджет кончился, в лог пишется `forced shutdown`, процесс выходит с кодом 1.

## Устойчивость

Настройки читаются в `internal/config` из env. В таблице приведены значения
из `.env.example`. Переменные из `.env` имеют приоритет.

| Push | Kafka | Значение | Назначение |
|---|---|---|---|
| `PUSH_RETRY_MAX_ATTEMPTS` | `BROKER_RETRY_MAX_ATTEMPTS` | 3 | Всего попыток с учётом первой |
| `PUSH_BACKOFF_INITIAL` | `BROKER_BACKOFF_INITIAL` | 100ms | Задержка перед первым повтором |
| `PUSH_BACKOFF_MAX` | `BROKER_BACKOFF_MAX` | 2s | Потолок задержки с учётом jitter |
| `PUSH_BACKOFF_MULTIPLIER` | `BROKER_BACKOFF_MULTIPLIER` | 2.0 | Множитель для каждого следующего повтора |
| `PUSH_BACKOFF_JITTER` | `BROKER_BACKOFF_JITTER` | 0.2 | Случайный разброс до ±20% |
| `PUSH_REQUEST_TIMEOUT` | `BROKER_REQUEST_TIMEOUT` | 1s / 3s | Общий бюджет задачи Push или одной публикации |

Первая попытка начинается сразу. Перед повтором с номером n, начиная с нуля,
базовая задержка равна `min(initial × multiplier^n, max)`. Случайный разброс
разносит повторы воркеров по времени. Отмена контекста прерывает ожидание.
У Kafka Writer выставлен `MaxAttempts=1`, повторами публикации управляет общий
пакет `infra/retry`. Kafka повторяет временные ошибки брокера, обрывы соединения
и таймауты в пределах бюджета. Ошибки авторизации и размера сообщения завершают вызов.

Push работает по gRPC. Повторяем `Unavailable`, `ResourceExhausted` и
`DeadlineExceeded`, пока жив контекст задачи. Для аналога HTTP 429
(`ResourceExhausted`) заголовок или трейлер `retry-after` задаёт задержку в
секундах или в формате HTTP-даты вместо backoff. При `InvalidArgument` тот же
запрос снова не пройдёт проверку, поэтому повтора нет. Все попытки одной задачи
сохраняют один `request_id`.

Все воркеры используют один token bucket. `PUSH_RATE_LIMIT_RPS=20` задаёт
скорость пополнения, `PUSH_RATE_LIMIT_BURST=40` задаёт начальный запас и его
предел. При обращении под мьютексом прибавляем токены за прошедшее время.
Каждая попытка расходует токен. При нехватке ждём за пределами блокировки
до пополнения или отмены задачи. Так краткий всплеск не приводит к немедленной
потере запроса, а время занятости воркера ограничено общим дедлайном.

Circuit breaker открывается после `PUSH_BREAKER_FAILURE_THRESHOLD=5` временных
ошибок подряд. В `open` воркер сразу получает ошибку без RPC. После
`PUSH_BREAKER_OPEN_TIMEOUT=10s` следующий вызов переводит автомат в `half-open`.
Допускаем до `PUSH_BREAKER_SUCCESS_THRESHOLD=2` проб. Два успеха закрывают
автомат, временная ошибка снова открывает его. Счётчик
`tripgo.breaker.transitions{state}` показывает переходы.

## Вариант A. Transactional Outbox

Выбран для сохранения события завершения при недоступности Kafka.
Миграция 00006 создаёт `outbox_events` и частичный индекс ожидающих событий.
В одной транзакции `Finish` обновляет поездку, добавляет запись истории и
сохраняет JSON события. Если любой шаг завершается ошибкой, PostgreSQL
откатывает все три изменения. Клиенту не нужно ждать ответа брокера.

`internal/worker/outbox` проверяет таблицу с интервалом `OUTBOX_POLL_INTERVAL=1s`.
За раз выбирает до `OUTBOX_BATCH_SIZE=100` готовых событий с
`FOR UPDATE SKIP LOCKED`. Для каждой поездки доступно только самое раннее
неопубликованное событие по `(created_at, id)`, даже когда оно отложено или
заблокировано другой репликой. Блокировки удерживаются до коммита пачки.

После подтверждения брокера publisher заполняет `published_at`. При ошибке
увеличивает `attempts`, записывает `last_error` и переносит `next_attempt_at`
по backoff брокера. Лимит попыток относится к одной публикации. Сохранённое
событие остаётся доступным для последующих опросов. Доставка как минимум
один раз. При сбое после отправки до коммита пачки возможен повтор с тем же
`event_id`. Получатель может использовать его для дедупликации.

| Метрика | Что показывает |
|---|---|
| `tripgo.retry.attempts{operation,outcome}` | Повторы и исходы для push и kafka, `retry`, `success`, `exhausted` |
| `tripgo.ratelimit.decisions{operation,result}` | Первое решение по попытке, `allowed` или `throttled` |
| `tripgo.outbox.pending` | Число неопубликованных строк при опросе |
| `tripgo.outbox.published{result}` | Результат отправки, `ok` или `error` |
| `tripgo.outbox.age` | Возраст самого старого ожидающего события в секундах |

### Проверка

На локальном стенде остановите брокер, завершите активную поездку и проверьте
состояние строки в PostgreSQL. После восстановления брокера сверьте
`event_id` в топике `trip.events.v1` с `id` строки и проверьте `published_at`.

```sql
SELECT id, aggregate_id, attempts, last_error, next_attempt_at, published_at
FROM outbox_events ORDER BY created_at DESC LIMIT 10;
```

Для проверки Push запустите сканер с активными поездками без свежих координат.
В отдельном терминале WSL выполните команды ниже. После замера нажмите Enter
для сброса. Для проверки открытия breaker используйте `{"fail_rate":1,"latency_ms":0}`.

```bash
(
  source .env
  admin="${PUSH_ADMIN_URL:-$PUSH_HTTP_URL}/admin/behaviour"
  patch_push() { curl -fsS -X POST "$admin" -H 'content-type: application/json' -d "$1"; }
  trap 'patch_push "{\"fail_rate\":0,\"latency_ms\":0}"' EXIT
  patch_push '{"fail_rate":0.5,"latency_ms":2000}'
  read -r -p 'Enter для сброса Push '
)
```

### Результаты локального прогона

Сравнивались сборка `598291e` и лабораторная 5. В каждом прогоне было
32 активные поездки, два обхода, 4 воркера и бюджет 1 с на задачу.
Для замера использовались `POSITION_CHECK_INTERVAL=10s`,
`POSITION_STALE_AFTER=1s` и `OTEL_METRIC_EXPORT_INTERVAL=1000`.
Настройки Push на время проверки — `{"fail_rate":0.5,"latency_ms":2000}`.

| Показатель | До | После |
|---|---:|---:|
| Занятые воркеры в срезе Prometheus во время второго обхода | 4 | 0 |
| Задачи в очереди в том же срезе | 8 | 0 |
| RPC со статусом DeadlineExceeded к этому срезу | 52 | 8 |
| Таймауты по логам за два полных обхода | 64 | 8 |
| Быстрые отказы открытого breaker за два обхода | 0 | 56 |
| Успешные задачи за два обхода | 0 | 0 |

Задержка превышала бюджет задачи. Пока один RPC ждал таймаут, на повтор
времени уже не оставалось. Выигрыш дал открытый breaker, который освободил
воркеры и сократил число сетевых вызовов. В отдельном прогоне с долей ошибок
1 и нулевой задержкой после сброса обоих полей в 0 метрики показали переходы
`open → half-open → closed`.

При остановленной Redpanda завершение вернуло `completed`, строка outbox
осталась с пустым `published_at` и заполненным `last_error`. После запуска
брокера в `trip.events.v1` пришло событие с тем же UUID, а в таблице
появилось время публикации.

## Упрощения лабораторной 3

- Сканер читает все подходящие поездки одним запросом без `LIMIT`.
- Очередь — FIFO-канал: порядок по давности сохраняется в пределах одного обхода.
- Время отправки пуша не хранится. Повторная постановка возможна на следующем
  тике после завершения предыдущей задачи, если свежая координата не пришла.
- Отменённая ожидающая задача остаётся в канале до чтения воркером, но пуш не отправляет.
- Задания со звёздочкой: выборка батчами и приоритетная очередь — не реализованы.
