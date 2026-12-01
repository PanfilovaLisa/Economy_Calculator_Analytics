import csv
import random
from datetime import datetime, timedelta
import os

# Параметры
TOTAL_DEALS = 1_500_000
OUTPUT_FILE = "huge_deals_1.5m.csv"

# Распределение типов
ANN_RATIO = 0.60
RGM_RATIO = 0.20
SIMPLE_RATIO = 0.20

# Бакеты (длительность в месяцах)
BUCKETS = {
    "1m": 1, "3m": 3, "6m": 6, "9m": 9, "1y": 12,
    "2y": 24, "3y": 36, "5y": 60, "10y": 120
}

# Модели досрочного погашения (для ANN)
PREPAYMENT_MODELS = [
    "PREPAYMENT_CONSUMER", "PREPAYMENT_MORTGAGE",
    "PREPAYMENT_AUTO", "PREPAYMENT_MR8_CRED", "PREPAYMENT_MR8_DEP"
]

# Заголовки (48 колонок, как в вашем CSV)
HEADERS = [
    "report_dttm", "discriminator", "deal_id", "currency_id", "start_principal_amt",
    "current_principal_amt", "deal_dttm", "maturity_dttm", "rate_type_cd", "interest_rate",
    "base_indicator_rate", "base_indicator", "interest_payment_rule_start_dttm",
    "interest_payment_rule_period_cd", "interest_payment_rule_day_num", "day_convention_cd",
    "regular_payment_rule_start_dttm", "regular_payment_rule_period_cd", "regular_payment_rule_day_num",
    "repricing_rule_start_dttm", "repricing_rule_period_cd", "repricing_rule_day_num",
    "accrued_interest", "product", "behavior_model_cd", "interest_payment", "principal_payment",
    "repricing_dttm_schedule", "repricing_dttm_rate_schedule", "repricing_dttm_rate_schedule_fixed",
    "cap_limit_interest_rate", "floor_limit_interest_rate", "sub_rate_type_cd", "sub_interest_rate",
    "sub_float_indicator", "sub_payment_rule_period_cd", "sub_payment_rule_day_num",
    "sub_payment_rule_start_dttm", "sub_repricing_rule_start_dttm", "sub_repricing_rule_period_cd",
    "sub_repricing_rule_day_num", "sub_cap_limit_interest_rate", "sub_floor_limit_interest_rate",
    "sub_coeff_index", "deal_report_dttm", "sub_repricing_rule_first_event_flg",
    "indicator_lag_cd", "sub_indicator_lag_cd"
]

def random_date(start_year=2015, end_year=2025):
    start = datetime(start_year, 1, 1)
    end = datetime(end_year, 12, 31)
    delta = end - start
    return (start + timedelta(days=random.randrange(delta.days))).strftime("%d.%m.%Y")

def add_months(date_str, months):
    """Добавляет месяцы к дате (строке DD.MM.YYYY)"""
    dt = datetime.strptime(date_str, "%d.%m.%Y")
    year = dt.year + (dt.month + months - 1) // 12
    month = (dt.month + months - 1) % 12 + 1
    day = min(dt.day, [31, 29 if year % 4 == 0 and (year % 100 != 0 or year % 400 == 0) else 28,
                       31, 30, 31, 30, 31, 31, 30, 31, 30, 31][month - 1])
    return datetime(year, month, day).strftime("%d.%m.%Y")

def pick_bucket():
    """Возвращает случайный бакет (из списка)"""
    return random.choice(list(BUCKETS.keys()))

def make_row(deal_id, disc):
    """Генерирует строку в зависимости от типа сделки"""
    report_dttm = "31.08.2022"
    deal_dttm = random_date(2015, 2022)
    rate = round(random.uniform(0.04, 0.20), 6)
    principal = round(random.uniform(10_000, 10_000_000), 2)

    # 10% депозитов (отрицательная сумма)
    if random.random() < 0.1:
        principal = -principal

    # Выбор бакета
    bucket_key = pick_bucket()
    months = BUCKETS[bucket_key]

    # Определяем maturity и period
    if disc == "ANN" and random.random() < 0.4:
        # 40% ANN — 30-летние (360 месяцев)
        total_months = 360
        period = "1M"
    else:
        total_months = months
        period = f"{months}M" if months < 12 else "1Y"

    # Maturity
    maturity_dttm = add_months(deal_dttm, total_months)

    # Тип ставки
    rate_type = "FIXED"
    base_indicator = ""

    # Правила выплат (1M или иное)
    payment_period = "1M" if disc == "ANN" and total_months == 360 else period

    row = [
        report_dttm,               # report_dttm
        disc,                      # discriminator
        deal_id,                   # deal_id
        "RUB",                     # currency_id
        "",                        # start_principal_amt
        principal,                 # current_principal_amt
        deal_dttm,                 # deal_dttm
        maturity_dttm,             # maturity_dttm
        rate_type,                 # rate_type_cd
        rate,                      # interest_rate
        "",                        # base_indicator_rate
        base_indicator,            # base_indicator
        deal_dttm,                 # interest_payment_rule_start_dttm
        payment_period,            # interest_payment_rule_period_cd
        "1",                       # interest_payment_rule_day_num
        "ACT/365",                 # day_convention_cd
        deal_dttm,                 # regular_payment_rule_start_dttm
        payment_period,            # regular_payment_rule_period_cd
        "1",                       # regular_payment_rule_day_num
        "", "", "",                # repricing_rule_*
        "consumer",                # product
        random.choice(PREPAYMENT_MODELS) if disc == "ANN" else "",  # behavior_model_cd
        "", "", "", "", "", "",    # interest_payment, principal_payment, repricing_schedule...
        "", "",                    # cap, floor
        "", "", "", "", "", "", "", "", "", "", "", "",  # sub_*
        report_dttm,               # deal_report_dttm
        "", "", ""                 # flags/lags
    ]
    return row

def main():
    print(f"Генерация {TOTAL_DEALS} сделок...")
    print(f"  ANN: {int(TOTAL_DEALS * ANN_RATIO)} (из них 40% — 30-летние)")
    print(f"  RGM: {int(TOTAL_DEALS * RGM_RATIO)}")
    print(f"  SIMPLE: {int(TOTAL_DEALS * SIMPLE_RATIO)}")

    with open(OUTPUT_FILE, mode='w', newline='', encoding='utf-8') as f:
        writer = csv.writer(f, delimiter=';')
        writer.writerow(HEADERS)

        for i in range(1, TOTAL_DEALS + 1):
            if i % 100_000 == 0:
                print(f"  ... {i} / {TOTAL_DEALS}")
            
            r = random.random()
            if r < ANN_RATIO:
                disc = "ANN"
            elif r < ANN_RATIO + RGM_RATIO:
                disc = "RGM"
            else:
                disc = "SIMPLE"
            
            row = make_row(i, disc)
            writer.writerow(row)

    size_mb = os.path.getsize(OUTPUT_FILE) / (1024 * 1024)
    print(f"Готово: {OUTPUT_FILE} ({size_mb:.1f} MB)")

if __name__ == "__main__":
    main()