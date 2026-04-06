# grinex-rate-service

gRPC-сервис для получения стакана USDT с биржи [Grinex](https://grinex.io).
Тянет ордербук, считает агрегаты (`topN`, `avgNM`), пишет в PostgreSQL.

## Быстрый старт

```bash
git clone <repo-url> grinex-rate-service
cd grinex-rate-service
make build
docker-compose up -d
```

После старта:
- gRPC: `:50051`
- HTTP (метрики + health): `:8080`
- PostgreSQL: `localhost:5432` (app/app/rates)

```bash
# health
grpcurl -plaintext localhost:50051 grpc.health.v1.Health/Check
curl http://localhost:8080/health

# запрос курса
grpcurl -plaintext -d '{
  "aggregations": [
    {"top_n": {"position": 1}},
    {"top_n": {"position": 5}},
    {"avg_nm": {"from": 1, "to": 5}}
  ]
}' localhost:50051 rates.v1.RatesService/GetRates
```

## Архитектура

```
transport/grpc  →  service  →  repository (pgxpool)
                      ↓
                 client/grinex (resty + OTel)
```

Четыре слоя: transport, service, data, domain. Service зависит от интерфейсов
`Fetcher` и `Storage` — тесты на моках, замена источника без переписывания.

## Ключевые решения

**decimal вместо float64.** Биржа отдаёт цены строками, мы их так и храним —
`shopspring/decimal` по всей цепочке до `NUMERIC(32,8)` в PostgreSQL. IEEE 754
для денег не подходит, `0.1 + 0.2 != 0.3`.

**pgx напрямую.** Одна таблица, один INSERT — GORM тут лишний.

**resty.** Требование задания + retry на 5xx из коробки, удобная OTel-обёртка.

**singleflight.** 10 одновременных `GetRates` → один HTTP-запрос к бирже.
Контекст внутри flight'а отвязан от вызывающего — если один клиент отвалится,
остальные не пострадают.

**Оборонительная сортировка.** Сортируем стакан на своей стороне — не полагаемся
на порядок от биржи.

**Дефолтный market — `usdta7a5`.** На Grinex пять рынков ([API](https://api-documentation.grinex.io/)):
`usdta7a5`, `usdtrub`, `a7a5rub`, `usda7a5`, `btcrub`. Пара `usdtrub`
(USDT/RUB) тоже подходит под задание, но `usdta7a5` выбрана как рынок
с минимальной комиссией (0.05% vs 0.1%) и наибольшей ликвидностью.
A7A5 — рублёвый стейблкоин (ERC-20, 1:1 к рублю). Market можно
переопределить через env `GRINEX_MARKET=usdtrub` или в каждом gRPC-запросе.

**Валидация market при старте.** Дёргаем `/api/v1/markets` один раз — опечатка
в конфиге ловится сразу. Если сеть недоступна — warning, не fatal.

**Миграции при старте.** goose + embed.FS, бинарь самодостаточен.

**JSONB для стакана.** `raw_asks`/`raw_bids` — аудит + пересчёт. `ask_top1`/`bid_top1` —
быстрый запрос текущего курса.

## gRPC API

```proto
service RatesService {
  rpc GetRates(GetRatesRequest) returns (GetRatesResponse);
}
```

Запрос:
```json
{
  "market": "usdta7a5",
  "aggregations": [
    {"top_n": {"position": 1}},
    {"avg_nm": {"from": 1, "to": 5}}
  ]
}
```

Ответ:
```json
{
  "fetched_at": "2026-04-05T10:23:45Z",
  "market": "usdta7a5",
  "results": [
    {"spec": {"top_n": {"position": 1}}, "ask": "80.88", "bid": "80.85"},
    {"spec": {"avg_nm": {"from": 1, "to": 5}}, "ask": "80.93200000", "bid": "80.72000000"}
  ]
}
```

Цены — строки (без потери точности при сериализации).

### Коды ошибок

| gRPC code | Когда |
|-----------|-------|
| `InvalidArgument` | пустой список агрегаций, некорректная позиция/диапазон |
| `FailedPrecondition` | в стакане недостаточно уровней для запрошенной агрегации |
| `Internal` | сеть, БД, парсинг — всё непредвиденное |

## Агрегации

Нумерация с **1**. Применяются к обеим сторонам (ask + bid).

- `topN {position: N}` — цена на позиции N. top1 = лучшая цена.
- `avgNM {from: N, to: M}` — среднее цен в `[N, M]` включительно. Точность 8 знаков.

Пример: asks = `[100, 101, 102, 103, 104]` → top1=100, top3=102, avg1_5=102.

## Конфигурация

Приоритет: **flags > env > defaults**.

| Env | Flag | Default |
|-----|------|---------|
| `GRPC_PORT` | `--grpc-port` | 50051 |
| `HTTP_PORT` | `--http-port` | 8080 |
| `DB_HOST` | `--db-host` | localhost |
| `DB_PORT` | `--db-port` | 5432 |
| `DB_USER` | `--db-user` | app |
| `DB_PASSWORD` | `--db-password` | app |
| `DB_NAME` | `--db-name` | rates |
| `DB_SSLMODE` | `--db-sslmode` | disable |
| `GRINEX_BASE_URL` | `--grinex-base-url` | https://grinex.io |
| `GRINEX_MARKET` | `--grinex-market` | usdta7a5 |
| `GRINEX_TIMEOUT` | `--grinex-timeout` | 5s |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `--otlp-endpoint` | (пусто = трейсинг выключен) |
| `LOG_LEVEL` | `--log-level` | info |
| `LOG_ENCODING` | `--log-encoding` | json |
| `SHUTDOWN_TIMEOUT` | `--shutdown-timeout` | 10s |

## Схема БД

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

## Разработка

Требования: Go 1.26+, Docker, buf, golangci-lint.

| Команда | Что делает |
|---------|-----------|
| `make build` | `bin/app` |
| `make test` | unit-тесты (-race) |
| `make test-integration` | testcontainers + PostgreSQL |
| `make lint` | golangci-lint |
| `make proto` | buf generate |
| `make docker-build` | Docker-образ |

## Тестирование

Unit: domain (агрегации), service (оркестрация, singleflight), client (парсинг, httptest), transport (proto↔domain маппинг), config.

Integration (тег `integration`): реальный PostgreSQL через testcontainers — INSERT, NUMERIC, JSONB, миграции.

## Observability

**Метрики** (`/metrics`): `grinex_requests_total`, `grinex_request_duration_seconds`,
`db_rates_insert_duration_seconds`, `grpc_rates_requests_total` + стандартные go/process.

**Трейсинг**: OTLP HTTP. Спаны на gRPC-хэндлерах (otelgrpc) и HTTP-вызовах (otelhttp).
Пусто `OTEL_EXPORTER_OTLP_ENDPOINT` = noop.

**Логи**: zap, JSON/console, уровень через `LOG_LEVEL`.

## Известные ограничения

- API Grinex документирован ([docs](https://api-documentation.grinex.io/)), но мы используем
  только публичные эндпоинты `/api/v1/markets` и `/api/v1/spot/depth`.
- При недоступности Grinex на старте валидация market пропускается (warning, не fatal).
  Ошибка проявится на первом GetRates.
- Кэша стакана нет — каждый вызов идёт на биржу (требование задания).
- Retry на БД нет — pgxpool переподключается сам.
