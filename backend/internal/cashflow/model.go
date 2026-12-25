package cashflow

import (
	"encoding/json"
	"fmt"
	"time"
)

// Типы строк в выходном CashFlow
const (
	TypeInterestPayment    = "interest_payment"     // платёж процентов
	TypePrincipalPayment   = "principal_payment"    // платёж тела долга (регулярный)
	TypePrepayment         = "prepayment"           // досрочное погашение тела (ручной график)
	TypeClosePayment       = "close_payment"        // техническая строка закрытия сделки
	TypeRepricing          = "repricing"            // переоценка ставки
	TypeTimeBucketEnd      = "time_bucket_end"      // конец временного бакета
	TypeSubInterestPayment = "sub_interest_payment" // платёж sub процентов
	TypeSubRepricing       = "sub_repricing"        // переоценка sub ставки
)

// Типы сделок
const (
	DiscANN    = "ANN"    // аннуитет: равный суммарный платёж
	DiscRGM    = "RGM"    // дифференцированный: равное тело, проценты на остаток
	DiscSIMPLE = "SIMPLE" // простой: тело в конце или по ручному графику
)

const (
	RateFloat = "FLOAT"
	RateFixed = "FIXED"
)

type Deal struct {
	ReportDate    time.Time `json:"report_dttm"`   // дата снимка портфеля
	Discriminator string    `json:"discriminator"` // тип сделки: ANN / RGM / SIMPLE
	DealID        int       `json:"deal_id"`       // ID сделки
	Currency      string    `json:"currency_id"`   // валюта (RUB/USD/...)

	StartPrincipalAmt   *float64 `json:"start_principal_amt"`   // первоначальная сумма (может быть пустой)
	CurrentPrincipalAmt float64  `json:"current_principal_amt"` // текущий остаток; если <0 -> депозит

	DealDate     time.Time `json:"deal_dttm"`        // дата выдачи сделки
	MaturityDate time.Time `json:"maturity_dttm"`    // дата погашения
	DealReportDt time.Time `json:"deal_report_dttm"` // дата отчёта по сделке

	RateType          string   `json:"rate_type_cd"`        // FIXED / FLOAT
	InterestRate      float64  `json:"interest_rate"`       // годовая ставка (0.075 = 7.5%)
	BaseIndicator     string   `json:"base_indicator"`      // имя индекса (CBKEY1M и т.п.)
	BaseIndicatorRate *float64 `json:"base_indicator_rate"` // значение индекса (для FLOAT)
	DayConvention     string   `json:"day_convention_cd"`   // ACT/365 или ACT/ACT ISDA
	AccruedInterest   *float64 `json:"accrued_interest"`    // накопленный процент на report_dttm

	CurrentPeriodInterestRate      *float64 `json:"current_period_interest_rate"`
	CurrentPeriodBaseIndicatorRate *float64 `json:"current_period_base_indicator_rate"`
	RepricingRuleFirstEventFlg     *int     `json:"repricing_rule_first_event_flg"`

	InterestPayStart  *time.Time `json:"interest_payment_rule_start_dttm"` // начало правила выплаты процентов
	InterestPayPeriod string     `json:"interest_payment_rule_period_cd"`  // периодичность выплаты процентов (1M/3M/...)
	InterestPayDayNum *int       `json:"interest_payment_rule_day_num"`    // день выплаты в месяце (anchor day)

	RegularPayStart  *time.Time `json:"regular_payment_rule_start_dttm"` // начало регулярных платежей тела
	RegularPayPeriod string     `json:"regular_payment_rule_period_cd"`  // периодичность платежей тела
	RegularPayDayNum *int       `json:"regular_payment_rule_day_num"`    // день платежа тела в месяце (anchor day)

	RepricingRuleStart  *time.Time `json:"repricing_rule_start_dttm"`          // начало правила переоценки ставки
	RepricingRulePeriod string     `json:"repricing_rule_period_cd"`           // период переоценки
	RepricingRuleDayNum *int       `json:"repricing_rule_day_num"`             // день переоценки
	RepricingDttmFloat  string     `json:"repricing_dttm_schedule"`            // список дат переоценки (строка)
	RepricingRateFloat  string     `json:"repricing_dttm_rate_schedule"`       // ставки по датам переоценки (строка)
	RepricingRateFixed  string     `json:"repricing_dttm_rate_schedule_fixed"` // фиксированные ставки по датам (строка)

	Product         string `json:"product"`           // продукт
	BehaviorModelCd string `json:"behavior_model_cd"` // модель досрочного погашения

	ManualInterestPayment  string `json:"interest_payment"`  // ручной график процентов
	ManualPrincipalPayment string `json:"principal_payment"` // ручной график тела: "2022-12-31,250000 2023-01-31,250000"

	CapLimitInterestRate   *float64 `json:"cap_limit_interest_rate"`   // верхняя граница ставки
	FloorLimitInterestRate *float64 `json:"floor_limit_interest_rate"` // нижняя граница ставки

	SubRateTypeCd             string     `json:"sub_rate_type_cd"`                   // под-ставка: тип (FIXED/FLOAT)
	SubInterestRate           *float64   `json:"sub_interest_rate"`                  // под-ставка: значение
	SubFloatIndicator         string     `json:"sub_float_indicator"`                // под-ставка: индекс
	SubPaymentRulePeriodCd    string     `json:"sub_payment_rule_period_cd"`         // под-ставка: периодичность
	SubPaymentRuleDayNum      *int       `json:"sub_payment_rule_day_num"`           // под-ставка: день
	SubPaymentRuleStartDttm   *time.Time `json:"sub_payment_rule_start_dttm"`        // под-ставка: начало
	SubRepricingRuleStartDttm *time.Time `json:"sub_repricing_rule_start_dttm"`      // под-ставка: начало переоценки
	SubRepricingRulePeriodCd  string     `json:"sub_repricing_rule_period_cd"`       // под-ставка: период переоценки
	SubRepricingRuleDayNum    *int       `json:"sub_repricing_rule_day_num"`         // под-ставка: день переоценки
	SubCapLimitInterestRate   *float64   `json:"sub_cap_limit_interest_rate"`        // под-ставка: cap
	SubFloorLimitInterestRate *float64   `json:"sub_floor_limit_interest_rate"`      // под-ставка: floor
	SubCoeffIndex             *float64   `json:"sub_coeff_index"`                    // под-ставка: коэффициент
	SubRepricingFirstEventFlg *int       `json:"sub_repricing_rule_first_event_flg"` // под-ставка: флаг первого события

	IndicatorLagCd    string `json:"indicator_lag_cd"`     // лаг индекса (напр. "-1M")
	SubIndicatorLagCd string `json:"sub_indicator_lag_cd"` // лаг под-индекса
}

type CashFlow struct {
	DealID        int    `json:"deal_id"`
	Scenario      string `json:"scenario"`
	Currency      string `json:"currency_cd"`
	Discriminator string `json:"discriminator"`

	BehaviorModelCd string    `json:"behavior_model_cd"`
	RateType        string    `json:"rate_type"`
	ReportDate      time.Time `json:"report_dttm"`
	PaymentType     string    `json:"payment_type"`
	DaysToPayment   int       `json:"days_to_payment"`
	TimeBucket      string    `json:"time_bucket"`

	StartDate        time.Time `json:"start_dttm"`
	PaymentDate      time.Time `json:"payment_dttm"`
	PrincipalAmount  float64   `json:"principal_amt"`
	InterestAmount   float64   `json:"interest_amt"`
	RemainingBalance float64   `json:"remaining_balance"`

	PrevRate    float64 `json:"prev_rate"`
	CurrentRate float64 `json:"current_rate"`

	SubRateType       string  `json:"sub_rate_type"`
	SubInterestAmount float64 `json:"sub_interest_amt"`
	SubPrevRate       float64 `json:"sub_prev_rate"`
	SubCurrentRate    float64 `json:"sub_current_rate"`
}

func (cf CashFlow) MarshalJSON() ([]byte, error) {
	type Alias CashFlow
	return json.Marshal(&struct {
		Alias
		ReportDate  string `json:"report_dttm"`
		StartDate   string `json:"start_dttm"`
		PaymentDate string `json:"payment_dttm"`
	}{
		Alias:       Alias(cf),
		ReportDate:  cf.ReportDate.Format("2006-01-02"),
		StartDate:   cf.StartDate.Format("2006-01-02"),
		PaymentDate: cf.PaymentDate.Format("2006-01-02"),
	})
}

func (cf CashFlow) GetDealID() int {
	return cf.DealID
}

func (cf CashFlow) GetPaymentDate() time.Time {
	return cf.PaymentDate
}

func (cf CashFlow) GetReportDate() time.Time {
	return cf.ReportDate
}

func (cf CashFlow) GetPaymentAmount() float64 {
	return cf.PrincipalAmount + cf.InterestAmount + cf.SubInterestAmount
}

func (cf CashFlow) GetDaysToPayment() int {
	return cf.DaysToPayment
}

// CashFlowCSVHeader возвращает заголовок CSV для плоской выгрузки CashFlow.
func CashFlowCSVHeader() string {
	return "deal_id;payment_type;payment_dttm;start_dttm;principal_amt;interest_amt;sub_interest_amt;remaining_balance;prev_rate;current_rate;sub_prev_rate;sub_current_rate;scenario;currency_cd;discriminator;behavior_model_cd;rate_type;report_dttm;days_to_payment;time_bucket\n"
}

// ToCSVRow возвращает строку CSV для одного CashFlow (без завершающего \n? — с \n).
func (cf CashFlow) ToCSVRow() string {
	return fmt.Sprintf("%d;%s;%s;%s;%.6f;%.6f;%.6f;%.6f;%.9f;%.9f;%.9f;%.9f;%s;%s;%s;%s;%s;%s;%d;%s\n",
		cf.DealID,
		cf.PaymentType,
		cf.PaymentDate.Format("2006-01-02"),
		cf.StartDate.Format("2006-01-02"),
		cf.PrincipalAmount,
		cf.InterestAmount,
		cf.SubInterestAmount,
		cf.RemainingBalance,
		cf.PrevRate,
		cf.CurrentRate,
		cf.SubPrevRate,
		cf.SubCurrentRate,
		cf.Scenario,
		cf.Currency,
		cf.Discriminator,
		cf.BehaviorModelCd,
		cf.RateType,
		cf.ReportDate.Format("2006-01-02"),
		cf.DaysToPayment,
		cf.TimeBucket,
	)
}
