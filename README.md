# grinex-rate-service

gRPC-сервис, который получает стакан пары `USDT/A7A5` с биржи
[Grinex](https://grinex.io), рассчитывает агрегаты (`topN`, `avgNM`) на
обеих сторонах стакана, сохраняет снимок в PostgreSQL и отдаёт результат
клиенту.

---

## Содержание

- [Быстрый старт](#быстрый-старт)
- [Архитектура](#архитектура)
- [Почему так, а не иначе](#почему-так-а-не-иначе)
- [gRPC API](#grpc-api)
- [Агрегации](#агрегации)
- [Конфигурация](#конфигурация)
- [Схема БД](#схема-бд)
- [Разработка](#разработка)
- [Тестирование](#тестирование)
- [Observability](#observability)
- [Известные ограничения](#известные-ограничения)

---

## Быстрый старт

Запуск полностью по сценарию из задания:

```bash
git clone <repo-url> grinex-rate-service
cd grinex-rate-service
make build
docker-compose up -d
```

После `docker-compose up -d`:

* PostgreSQL поднимается на `localhost:5432` (user/pass/db: `app`/`app`/`rates`);
* приложение запускается, применяет миграции и слушает gRPC на `:50051`
  и HTTP (метрики + health) на `:8080`.

Проверка работоспособности:

```bash
# gRPC health
grpcurl -plaintext localhost:50051 grpc.health.v1.Health/Check

# HTTP health (с проверкой соединения к БД)
curl http://localhost:8080/health

# Вызов GetRates
grpcurl -plaintext -d '{
  "aggregations": [
    {"top_n": {"position": 1}},
    {"top_n": {"position": 5}},
    {"avg_nm": {"from": 1, "to": 5}}
  ]
}' localhost:50051 rates.v1.RatesService/GetRates

# Посмотреть сохранённые снимки
docker-compose exec postgres psql -U app -d rates -c \
  "SELECT id, market, fetched_at, ask_top1, bid_top1 FROM rates ORDER BY id DESC LIMIT 5;"
```

Тесты:

```bash
make test              # unit-тесты (быстро, без внешних зависимостей)
make test-integration  # интеграционные тесты репозитория (поднимает Postgres в testcontainers)
```

---

## Архитектура

```
┌────────────────────────────────────────────────────────────────────┐
│  cmd/app           wiring, graceful shutdown, HTTP /metrics /health│
└─────────┬──────────────────────────────────────────────────────────┘
          │
┌─────────▼──────────┐    ┌─────────────────────┐    ┌──────────────┐
│ transport/grpc     │───▶│  service            │───▶│ repository   │
│ (protobuf mapping) │    │  (orchestration)    │    │  (pgxpool)   │
└────────────────────┘    └──────────┬──────────┘    └──────┬───────┘
                                     │                      │
                                     ▼                      ▼
                           ┌────────────────┐     ┌──────────────────┐
                           │ client/grinex  │     │  PostgreSQL      │
                           │ (resty + OTel) │     │  (JSONB + top1)  │
                           └────────────────┘     └──────────────────┘
```

Четыре слоя, зависимости направлены внутрь:

| Слой | Пакет | Ответственность |
|------|-------|-----------------|
| Transport | `internal/transport/grpc` | Маппинг protobuf ↔ domain, статус-коды gRPC |
| Service   | `internal/service`         | Оркестрация: fetch → aggregate → persist |
| Data      | `internal/repository`, `internal/client/grinex` | Доступ к БД и внешнему API |
| Domain    | `internal/domain`          | Типы стакана, алгоритмы агрегаций |

`service` зависит от интерфейсов `Fetcher` и `Storage`, а не от конкретных
реализаций — это даёт чистые unit-тесты на моках и возможность легко заменить
источник данных.

---

## Почему так, а не иначе

Каждое решение принималось осознанно. Ниже — альтернативы и аргументы.

**`decimal.Decimal` для цен и объёмов.** Использование `float64` для денег —
классическая ошибка: `0.1 + 0.2 != 0.3` в IEEE 754. Биржа отдаёт цены строками
именно для сохранения точности, и мы сохраняем эту точность по всей цепочке
(HTTP → domain → PostgreSQL `NUMERIC(32, 8)` → JSON строкой в ответе).

**pgx/v5 напрямую, без ORM.** У нас ровно один INSERT. GORM добавил бы слой
рефлексии, свои квирки работы с `NUMERIC`/`JSONB` и усложнил бы трейсинг.
sqlx избыточен при таком размере. pgx даёт нативный PostgreSQL-протокол,
встроенный пул и типобезопасные decoders.

**resty, а не `net/http`.** Во-первых, это требование задания. Во-вторых,
resty даёт из коробки retry на 5xx и сетевых ошибках, единый таймаут и простую
интеграцию с OTel через `otelhttp.Transport` — обёртка HTTP-клиента одной строкой.

**Оборонительная сортировка стакана.** Биржа *обычно* отдаёт asks по возрастанию,
bids по убыванию, но полагаться на это — приглашение к незаметному багу. Мы
сортируем на своей стороне перед любыми вычислениями, чтобы `topN` всегда
работал от "лучшей" цены.

**buf, а не protoc напрямую.** `protoc` с плагинами — это версионирование
плагинов руками, ломкие `PATH`-зависимости и ручные флаги. `buf generate`
декларативен, воспроизводим и даёт бесплатный линтинг proto через `buf lint`.

**Миграции применяются приложением на старте.** Альтернатива — отдельный
init-контейнер — даёт лучшую изоляцию, но усложняет compose без пользы для
сервиса такого размера. Миграции встроены через `embed.FS` в бинарь, поэтому
Docker-образ самодостаточен.

**JSONB + денормализованный top1 в таблице `rates`.** Храним полный стакан в
`raw_asks`/`raw_bids` (аудит + возможность пересчёта) и отдельными колонками
`ask_top1`/`bid_top1` (быстрый запрос "текущий курс" без парсинга JSONB).
Нормализация в таблицу `rate_levels` была бы правильнее для большой системы,
но для одного эндпоинта — over-engineering.

**Параметризованный `market`, дефолт `usdta7a5`.** Задание просит "курс
USDT" без явной пары. USDT — стейблкоин, сам по себе курса не имеет; на
Grinex всего четыре рынка (`/api/v1/markets`): `usdta7a5`, `a7a5rub`,
`usda7a5`, `usdrub`. Прямой пары USDT/RUB нет — рублёвый курс USDT
получается транзитивно через рублёвый стейблкоин **A7A5** (ERC-20 токен
с привязкой 1:1 к рублю): `USDT/RUB ≈ usdta7a5 × a7a5rub`. Мы берём
`usdta7a5` (USDT/A7A5) как наиболее близкую к требованию и оставляем
возможность переопределить через env или в каждом gRPC-запросе.

При старте приложение один раз дёргает `/api/v1/markets` и проверяет,
что настроенный market действительно существует — опечатка в
`GRINEX_MARKET` ловится сразу, а не на первом пользовательском запросе.

**envconfig + flag, а не viper.** ~15 параметров, нет horeload и нет YAML.
`envconfig` (struct-теги) + стандартный `flag` — 100 строк кода, прозрачно.
Viper принёс бы зависимости на yaml/toml/etcd без пользы.

**Стандартный `grpc.health.v1`, а не кастомный health-метод.** Ревьюеры
и k8s умеют работать именно с этим контрактом из коробки.

**distroless-образ.** ~2 MB итоговый размер, без шелла (сложнее проэксплойтить),
без пакетного менеджера и CVE из базового дистрибутива.

**Интеграционные тесты через testcontainers, а не мок репозитория.** Код
под тестом — это SQL. Мок репозитория проверял бы только то, что мы вызываем
правильную сигнатуру своего же мока. testcontainers поднимают настоящий
PostgreSQL в Docker на время теста.

---

## gRPC API

```proto
service RatesService {
  rpc GetRates(GetRatesRequest) returns (GetRatesResponse);
}
```

### Запрос

```json
{
  "market": "usdta7a5",               // optional, defaults to GRINEX_MARKET
  "aggregations": [
    { "top_n":  { "position": 1 } },
    { "top_n":  { "position": 5 } },
    { "avg_nm": { "from": 1, "to": 5 } }
  ]
}
```

### Ответ

```json
{
  "fetched_at": "2026-04-05T10:23:45Z",
  "source_ts":  "2026-04-05T10:23:44Z",
  "market": "usdta7a5",
  "results": [
    { "spec": { "top_n":  { "position": 1 } }, "ask": "80.88", "bid": "80.85" },
    { "spec": { "top_n":  { "position": 5 } }, "ask": "81.00", "bid": "80.60" },
    { "spec": { "avg_nm": { "from": 1, "to": 5 } }, "ask": "80.93200000", "bid": "80.72000000" }
  ]
}
```

Цены передаются строками десятичных чисел — это устраняет потери точности
при сериализации через JSON и одинаково интерпретируется на всех языках.

### Коды ошибок

| gRPC code           | Когда возвращается |
|---------------------|---------------------|
| `InvalidArgument`   | пустой список агрегаций, некорректная позиция/диапазон, выход за границы стакана |
| `Internal`          | любая непредвиденная ошибка (сеть, БД, парсинг) |

---

## Агрегации

Обе агрегации применяются и к ask-стороне, и к bid-стороне. Нумерация позиций
начинается с **1** (как в тексте задания).

**`topN { position: N }`** — цена по N-й позиции стороны:

* `top1` на asks — лучшая (минимальная) цена продажи;
* `top1` на bids — лучшая (максимальная) цена покупки;
* `top5` — 5-я по приоритету цена.

**`avgNM { from: N, to: M }`** — среднее арифметическое цен в диапазоне `[N; M]`
включительно. Точность частного — 8 знаков (совпадает со шкалой `NUMERIC(32, 8)`
в БД).

Пример: если asks = `[100, 101, 102, 103, 104]`:

* `top1 = 100`, `top3 = 102`
* `avg1_5 = (100+101+102+103+104)/5 = 102`
* `avg1_3 = (100+101+102)/3 = 101`

---

## Конфигурация

Порядок приоритета: **flags > env > defaults**.

| Переменная окружения | Флаг | Дефолт | Описание |
|----------------------|------|--------|----------|
| `GRPC_PORT`          | `--grpc-port`        | `50051` | Порт gRPC-сервера |
| `HTTP_PORT`          | `--http-port`        | `8080`  | Порт HTTP (метрики + health) |
| `DB_HOST`            | `--db-host`          | `localhost` | Хост PostgreSQL |
| `DB_PORT`            | `--db-port`          | `5432`  | Порт PostgreSQL |
| `DB_USER`            | `--db-user`          | `app`   | Пользователь PostgreSQL |
| `DB_PASSWORD`        | `--db-password`      | `app`   | Пароль PostgreSQL |
| `DB_NAME`            | `--db-name`          | `rates` | Имя БД |
| `DB_SSLMODE`         | `--db-sslmode`       | `disable` | libpq sslmode |
| `GRINEX_BASE_URL`    | `--grinex-base-url`  | `https://grinex.io` | Базовый URL биржи |
| `GRINEX_MARKET`      | `--grinex-market`    | `usdta7a5` | Дефолтная пара |
| `GRINEX_TIMEOUT`     | `--grinex-timeout`   | `5s`    | HTTP-таймаут клиента |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `--otlp-endpoint` | `` | Адрес OTLP-коллектора; пусто = трейсинг выключен |
| `LOG_LEVEL`          | `--log-level`        | `info`  | `debug`/`info`/`warn`/`error` |
| `LOG_ENCODING`       | `--log-encoding`     | `json`  | `json` для prod, `console` для dev |
| `SHUTDOWN_TIMEOUT`   | `--shutdown-timeout` | `10s`   | Таймаут graceful shutdown |

---

## Схема БД

Одна таблица `rates`:

```sql
CREATE TABLE rates (
    id          BIGSERIAL PRIMARY KEY,
    market      TEXT           NOT NULL,
    fetched_at  TIMESTAMPTZ    NOT NULL,
    source_ts   TIMESTAMPTZ    NOT NULL,
    ask_top1    NUMERIC(32, 8) NOT NULL,
    bid_top1    NUMERIC(32, 8) NOT NULL,
    raw_asks    JSONB          NOT NULL,
    raw_bids    JSONB          NOT NULL,
    aggregates  JSONB          NOT NULL
);
CREATE INDEX idx_rates_market_fetched_at ON rates (market, fetched_at DESC);
```

Сырой стакан сохраняется в JSONB: если в будущем потребуется новая агрегация,
её можно пересчитать по историческим данным без обращения к бирже.

Миграции — `migrations/*.sql`, инструмент `goose`, применяются автоматически
при старте приложения.

---

## Разработка

### Требования

* Go 1.25+
* Docker (для docker-compose и testcontainers)
* `buf` — для перегенерации proto (`make proto`)
* `golangci-lint` — для `make lint`
* `goose` — если нужно запустить миграции вне приложения (`make migrate-up`)

### Make-цели

| Команда | Что делает |
|---------|-----------|
| `make build`            | Сборка бинаря в `bin/app` |
| `make run`              | Запуск через `go run` |
| `make test`             | Unit-тесты с `-race` и покрытием |
| `make test-integration` | Интеграционные тесты (testcontainers) |
| `make lint`             | golangci-lint |
| `make proto`            | Перегенерация proto через buf |
| `make migrate-up`       | Применение миграций вручную |
| `make docker-build`     | Сборка Docker-образа |

### Как добавить миграцию

Создать файл `migrations/0000N_description.sql` с секциями
`-- +goose Up` / `-- +goose Down`. Файл попадёт в бинарь через `embed.FS`
и применится при старте.

### Как добавить новую агрегацию

1. Добавить вариант в `oneof` в `api/proto/rates/v1/rates.proto`.
2. `make proto`.
3. Добавить `AggregationKind` в `internal/domain/rate.go` и реализацию в
   `internal/domain/aggregate.go`.
4. Добавить маппинг в `internal/transport/grpc/handler.go`
   (`fromProtoAggregations` и `toProtoSpec`).
5. Тесты в `internal/domain/aggregate_test.go` и `handler_test.go`.

---

## Тестирование

Unit-тесты покрывают ключевую логику:

* `internal/domain` — алгоритмы агрегаций (happy path + граничные случаи);
* `internal/service` — оркестрация и обработка ошибок;
* `internal/client/grinex` — парсинг ответа биржи, сетевые ошибки, таймауты;
* `internal/transport/grpc` — маппинг proto ↔ domain, маппинг ошибок в gRPC-коды;
* `internal/config` — env/flag override, формирование DSN.

Интеграционные тесты (билд-тег `integration`, запуск `make test-integration`)
поднимают настоящий PostgreSQL через `testcontainers-go` и проверяют SQL:

* корректную вставку `NUMERIC` и JSONB;
* применение миграций;
* `Ping` живого соединения.

---

## Observability

### Метрики (Prometheus)

Эндпоинт: `http://<host>:8080/metrics`

Кастомные метрики:

* `grinex_requests_total{status}` — счётчик запросов к бирже;
* `grinex_request_duration_seconds{status}` — гистограмма длительностей;
* `db_rates_insert_duration_seconds` — гистограмма INSERT в БД;
* `grpc_rates_requests_total{code}` — счётчик gRPC-вызовов.

Плюс стандартные `go_*` и `process_*` коллекторы.

### Трейсинг (OpenTelemetry)

Задайте `OTEL_EXPORTER_OTLP_ENDPOINT` (например, `localhost:4318`) для отправки
трейсов по OTLP HTTP. Если переменная пустая — трейсинг отключён, сервис
работает без изменений.

Автоматически создаются спаны:

* gRPC-хэндлеры (через `otelgrpc` StatsHandler);
* исходящие HTTP-запросы к Grinex (через `otelhttp.Transport`).

### Логи

`zap` со структурированным JSON (или `console` для локальной разработки).
Уровень настраивается через `LOG_LEVEL`.

---

## Производительность и компромиссы

Сервис спроектирован как «разумно быстрый» с честным приоритетом читаемости
и аудируемости над максимальным throughput. Ниже — известные компромиссы и
то, как их снять, если потребуется рост нагрузки.

| Компромисс | Цена | Когда менять |
|------------|------|--------------|
| Сохранение полного стакана в JSONB на каждый `GetRates` | +1 IO на 2 крупных JSONB на запрос | Если QPS > нескольких десятков — перейти на асинхронную запись через канал или хранить только top1+агрегаты |
| Синхронная запись в БД блокирует ответ клиенту | Латентность ответа = `Grinex + INSERT` | Write-behind: ответить клиенту, писать в БД фоновым воркером батчами через `COPY` |
| `sort.Slice` на обеих сторонах каждый запрос | `O(n log n)` дважды | Доверять порядку биржи и опустить сортировку — но можно сломаться молча при смене контракта |
| `pgxpool` с дефолтами | Ограниченная параллельность под нагрузкой | Тюнить `pool_max_conns` через DSN query-параметр |
| Парсинг цен через `decimal.Decimal` | Аллокация big.Int на каждую цену | Если это bottleneck — sync.Pool для decimal, либо fixed-point на `int64` (цена × 10^8) |

В текущем виде сервис рассчитан на нагрузку порядка десятков RPS — для
тестового задания и внутренних админ-операций этого с большим запасом.
Для хота пути торговой системы архитектура должна пересматриваться:
write-behind + кэш стакана + отказ от full-snapshot персистинга.

## Известные ограничения

* **API Grinex публично не документирован.** Эндпоинты `/api/v1/markets`
  и `/api/v1/spot/depth?symbol=usdta7a5` и формат ответа (цены/объёмы
  строками, timestamp в Unix seconds, asks↑/bids↓) определены
  эмпирически — если биржа поменяет контракт, клиент сломается. Защиты:
  мы парсим с явными ошибками, сортируем стакан на своей стороне и
  храним сырой ответ в JSONB для аудита и пересчёта. Rate-limit
  заголовков API не возвращает; если есть ограничение, оно проявится
  как `429`.
* **Retry на БД намеренно нет.** `pgxpool` переподключается автоматически;
  для тестового объёма этого достаточно, add-on выглядел бы избыточно.
* **Кэширования стакана нет.** Задание требует "сохранять курс при каждом
  вызове" — значит каждый вызов `GetRates` идёт на биржу.
* **Rate-limiter нет.** Сервис предполагается внутренним; rate-limiter
  уместно выносить на edge-шлюз, а не в само приложение.
