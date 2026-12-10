# HTTP API — Справочник

[← Назад к README](../README.md)

Сервис предоставляет HTTP API для расчёта `NPV`, `ΔNPV`, экономического капитала (`EC`) и генерации сценарных денежных потоков по портфелю сделок.

* **Текущий адрес развёрнутого стенда:** `http://84.201.130.65:8082`
* **Адрес при локальном запуске по умолчанию:** `http://127.0.0.1:8082`

---

## Содержание

1. [Обзор эндпоинтов](#1-обзор-эндпоинтов)
2. [`GET /health` — проверка доступности](#2-get-health--проверка-доступности)
3. [`GET /scenarios` — список сценариев](#3-get-scenarios--список-сценариев)
4. [`POST /calculate` — расчёт NPV, ΔNPV и EC](#4-post-calculate--расчёт-npv-δnpv-и-ec)
   - [Параметры запроса (флаги формы)](#параметры-запроса-флаги-формы)
   - [Важная особенность возврата `cashflow` для `FIXED` и `FLOAT`](#важная-особенность-возврата-cashflow-для-fixed-и-float)
   - [Режим 1: Агрегированный расчёт (`summary_only=true`)](#режим-1-агрегированный-расчёт-summary_onlytrue)
   - [Режим 2: Детальный расчёт по сделкам (`summary_only=false`)](#режим-2-детальный-расчёт-по-сделкам-summary_onlyfalse)
   - [Режим 3: Детальный расчёт с потоками (`include_cashflow=true`)](#режим-3-детальный-расчёт-с-потоками-include_cashflowtrue)
5. [`POST /cashflow/csv` — экспорт потоков в CSV](#5-post-cashflowcsv--экспорт-потоков-в-csv)
6. [Коды ответов и обработка ошибок](#6-коды-ответов-и-обработка-ошибок)

---

## 1. Обзор эндпоинтов

| Метод и путь | Назначение |
|---|---|
| `GET /health` | Проверка работоспособности сервера. |
| `GET /scenarios` | Получение списка поддерживаемых сценариев (`Baseline` и 6 шоков). |
| `POST /calculate` | Расчёт `NPV`, `ΔNPV`, `EC` (и опционально бакетов / денежных потоков) по CSV-файлу сделок. |
| `POST /cashflow/csv` | Генерация всех денежных потоков по всем сценариям и сохранение результата в CSV-файл на сервере. |

---

## 2. `GET /health` — проверка доступности

### Запрос
```bash
curl -X GET 'http://84.201.130'
```

### Ответ (`200 OK`)
```json
{
  "status": "ok"
}
```

---

## 3. `GET /scenarios` — список сценариев

### Запрос
```bash
curl -X GET 'http://84.201.130'
```

### Ответ (`200 OK`)
```json
{
  "baseline": "Baseline",
  "scenarios": [
    "Parallel_Up",
    "Parallel_Down",
    "Short_Up",
    "Short_Down",
    "Steepener",
    "Flattener"
  ]
}
```

---

## 4. `POST /calculate` — расчёт NPV, ΔNPV и EC

Принимает CSV-файл со сделками (`Content-Type: multipart/form-data`), загружает рыночные кривые на дату отчёта (`report_dttm`), строит графики платежей и возвращает оценку по базовому и 6 шоковым сценариям.

### Параметры запроса (флаги формы)

| Поле формы (`-F`) | Тип / значения | По умолчанию | Лимит сделок | Назначение |
|---|---|---|---|---|
| `file` | CSV-файл (разделитель `;`) | *обязательно* | до `MAX_UPLOAD_BYTES` (1 ГБ) | Входной портфель сделок. Все строки должны иметь одинаковый `report_dttm`. |
| `summary_only` | `true` / `false` | `false` | Без ограничений (500 000+) | `true` — вернуть только агрегированные итоги по портфелю (`total_npv`, `total_dnpv`, `total_ec`). `false` — вернуть массив `results` по каждой сделке. |
| `include_buckets` | `true` / `false` | `false` | `<= 2 000` (при `summary_only=false`) | Включить разбивку `NPV` и `ΔNPV` по 19 временным бакетам (`1d`, `1m`, `3m`, ..., `30y`). Работает как в детальном, так и в агрегированном режиме. |
| `include_cashflow` | `true` / `false` | `false` | `<= 100` (только при `summary_only=false`) | Включить в ответ массив всех событий денежного потока (`cashflow`) по каждой сделке. **Несовместимо с `summary_only=true`** (`400 Bad Request`). |

> **Примечание:** при `summary_only=false` без флагов `include_buckets` и `include_cashflow` максимальный размер портфеля составляет **10 000 сделок** (при превышении возвращается `413 Request Entity Too Large`).

> **Примечание:** поддерживается только валюта `RUB` — сервис кривых отдаёт только рублёвые кривые бескупонной доходности Мосбиржи, а пересчитывать их в другие валюты через спот-курс методологически неверно. Сделки с пустой или отличной от `RUB` валютой не роняют весь запрос: они учитываются в `deals_errors` и попадают в `errors`, а в `total_*` и `results` не включаются.

---

### Важная особенность возврата `cashflow` для `FIXED` и `FLOAT`

При включении `include_cashflow=true` (и при выгрузке в `POST /cashflow/csv`) состав сценариев в массиве `cashflow` зависит от типа ставки сделки:

* **Если сделка с плавающей ставкой (`rate_type_cd = FLOAT` или `sub_rate_type_cd = FLOAT`):**
  будущие ставки зависят от кривой сценария, поэтому в `cashflow` возвращаются потоки **по всем 7 сценариям** (`Baseline`, `Parallel_Up`, `Parallel_Down`, `Short_Up`, `Short_Down`, `Steepener`, `Flattener`).
* **Если сделка полностью фиксированная (`rate_type_cd = FIXED` и вторая нога не `FLOAT`):**
  денежные потоки не зависят от процентного шока, поэтому чтобы не дублировать одинаковые строки 7 раз, в `cashflow` возвращается поток **только для сценария `Baseline`** (при этом `npv` и `dnpv` всё равно рассчитываются по всем 7 сценариям).

---

### Режим 1: Агрегированный расчёт (`summary_only=true`)

Рекомендуется для массового расчёта больших портфелей (10 000 – 500 000+ сделок).

#### Команда `curl`
```bash
curl -X POST 'http://84.201.130.65:8082/calculate' \
  -F "file=@deals_500k.csv" \
  -F "summary_only=true"
```

#### Точный ответ (`200 OK`)
```json
{
  "curve_date": "2022-08-31",
  "scenario_version": "irrbb_v1_a6a304e2d32aba4c",
  "summary_only": true,
  "deals_loaded": 500000,
  "deals_errors": 0,
  "total_npv": {
    "Baseline": 145820410.25,
    "Flattener": 144110205.80,
    "Parallel_Down": 152940112.40,
    "Parallel_Up": 139105330.15,
    "Short_Down": 149220510.00,
    "Short_Up": 142501980.60,
    "Steepener": 147315400.90
  },
  "total_dnpv": {
    "Flattener": -1710204.45,
    "Parallel_Down": 7119702.15,
    "Parallel_Up": -6715080.10,
    "Short_Down": 3400099.75,
    "Short_Up": -3318429.65,
    "Steepener": 1494990.65
  },
  "total_ec": -6715080.10
}
```
*(Если дополнительно передать `-F "include_buckets=true"`, в корне ответа появятся поля `total_npv_by_bucket` и `total_dnpv_by_bucket` с разбивкой по бакетам).*

---

### Режим 2: Детальный расчёт по сделкам (`summary_only=false`)

#### Команда `curl`
```bash
curl -X POST 'http://84.201.130.65:8082/calculate' \
  -F "file=@deals.csv" \
  -F "include_buckets=true"
```

#### Точный ответ (`200 OK`)
```json
{
  "curve_date": "2022-08-31",
  "scenario_version": "irrbb_v1_a6a304e2d32aba4c",
  "deals_loaded": 1,
  "deals_errors": 0,
  "results": [
    {
      "deal_id": 31,
      "npv": {
        "Baseline": 499120.45,
        "Flattener": 498310.12,
        "Parallel_Down": 502410.88,
        "Parallel_Up": 495890.30,
        "Short_Down": 500915.40,
        "Short_Up": 497340.15,
        "Steepener": 499820.60
      },
      "npv_by_bucket": {
        "Baseline": {
          "1m": 104615.20,
          "3m": 203410.15,
          "6m": 191095.10
        },
        "Parallel_Up": {
          "1m": 104490.10,
          "3m": 202310.05,
          "6m": 189090.15
        }
      },
      "dnpv": {
        "Flattener": -810.33,
        "Parallel_Down": 3290.43,
        "Parallel_Up": -3230.15,
        "Short_Down": 1794.95,
        "Short_Up": -1780.30,
        "Steepener": 700.15
      },
      "dnpv_by_bucket": {
        "Parallel_Up": {
          "1m": -125.10,
          "3m": -1100.10,
          "6m": -2004.95
        }
      },
      "ec": -3230.15
    }
  ],
  "errors": []
}
```
*(Если в файле были отдельные некорректные сделки, они попадут в массив `"errors": [{"deal_id": 15, "error": "..."}]` без остановки расчёта остальных сделок).*

---

### Режим 3: Детальный расчёт с потоками (`include_cashflow=true`)

#### Команда `curl`
```bash
curl -X POST 'http://84.201.130.65:8082/calculate' \
  -F "file=@deals_small.csv" \
  -F "include_cashflow=true"
```

#### Точный ответ (`200 OK`)
```json
{
  "curve_date": "2022-08-31",
  "scenario_version": "irrbb_v1_a6a304e2d32aba4c",
  "deals_loaded": 1,
  "deals_errors": 0,
  "results": [
    {
      "deal_id": 31,
      "npv": {
        "Baseline": 499120.45,
        "Parallel_Up": 495890.30
      },
      "dnpv": {
        "Parallel_Up": -3230.15
      },
      "ec": -3230.15,
      "cashflow": [
        {
          "DealID": 31,
          "Scenario": "Baseline",
          "Currency": "RUB",
          "Discriminator": "SIMPLE",
          "BehaviorModelCd": "",
          "RateType": "FLOAT",
          "ReportDate": "2022-08-31T00:00:00Z",
          "PaymentType": "interest_payment",
          "DaysToPayment": 1,
          "TimeBucket": "1d",
          "StartDate": "2022-08-01T00:00:00Z",
          "PaymentDate": "2022-09-01T00:00:00Z",
          "PrincipalAmount": 0,
          "InterestAmount": 5520.55,
          "RemainingBalance": 500000,
          "PrevRate": 0.13,
          "CurrentRate": 0.13,
          "SubRateType": "",
          "SubInterestAmount": 0,
          "SubPrevRate": 0,
          "SubCurrentRate": 0
        }
      ]
    }
  ],
  "errors": []
}
```

---

## 5. `POST /cashflow/csv` — экспорт потоков в CSV

Используется для выгрузки полного графика платежей и событий репрайсинга по большим портфелям (когда JSON с `include_cashflow=true` превышает лимит в 100 сделок).

* Для `FLOAT`-сделок в файл записываются строки по всем 7 сценариям (`Baseline` + 6 шоков).
* Для `FIXED`-сделок в файл записываются строки только для `Baseline`.

#### Команда `curl`
```bash
curl -X POST 'http://84.201.130.65:8082/cashflow/csv' \
  -F "file=@deals.csv"
```

#### Точный ответ (`200 OK`)
```json
{
  "status": "success",
  "saved_to": "../output/deals_cashflows_20261209_012500.csv",
  "deals": 1000,
  "rows": 84520,
  "deal_errors": 0,
  "row_errors": 0,
  "first_row_error": ""
}
```

## 6. Коды ответов и обработка ошибок

При критической ошибке уровня всего запроса сервер возвращает соответствующий HTTP-статус и JSON вида:

```json
{
  "error": "описание причины ошибки"
}
```

| HTTP-статус | Причина |
|---|---|
| `200 OK` | Запрос успешно обработан. |
| `400 Bad Request` | Не передано поле `file`, ошибка парсинга формы, недопустимое сочетание флагов (`summary_only=true` + `include_cashflow=true`) или разные даты `report_dttm` внутри одного CSV-файла. |
| `413 Request Entity Too Large` | Файл превышает `MAX_UPLOAD_BYTES` (1 ГБ) или количество сделок превышает лимит детального JSON-ответа (`100` при `include_cashflow=true`, `2 000` при `include_buckets=true`, `10 000` при `summary_only=false`). |
| `415 Unsupported Media Type` | Заголовок `Content-Type` не является `multipart/form-data`. |
| `500 Internal Server Error` | Внутренняя ошибка записи или закрытия выходного CSV-файла в `/cashflow/csv`. |
| `503 Service Unavailable` | Внешний сервис кривых (`CURVE_SERVICE_URL`) недоступен или не вернул кривые на запрошенную дату отчёта. |

> **Примечание об ошибках отдельных сделок:** если ошибка возникает на уровне конкретной строки или сделки (например, нулевой остаток долга, дата погашения раньше даты отчёта или отсутствие исторического индекса на дату фиксинга), запрос всё равно завершается со статусом `200 OK`, а ошибочные сделки фиксируются в счётчике `deals_errors` (и в массиве `errors` при `summary_only=false`).