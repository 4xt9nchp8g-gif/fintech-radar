package telegram

import (
	"context"
	"fmt"
	"log"
	"time"

	"fintech-radar/internal/service"
	"fintech-radar/internal/storage"
)

func loadExpenseRisk(ctx context.Context, queries *storage.Queries, session moneySession) service.ExpenseRisk {
	if session.request.Type != "expense" {
		return service.ExpenseRisk{}
	}
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	risk, err := service.PreviewExpenseRisk(dbCtx, queries, session.request.UserID,
		incomeToday(session.location), session.request.AmountCents)
	if err != nil {
		log.Printf("PreviewExpenseRisk: %v", err)
		return service.ExpenseRisk{}
	}
	return risk
}

func expenseLimitWarningText(risk service.ExpenseRisk) string {
	if !risk.Known {
		return "Прогноз дневного лимита недоступен."
	}
	if !risk.Exceeded {
		return ""
	}
	text := fmt.Sprintf("⚠️ Превышен дневной лимит.\nДневной лимит: %s.", formatMoney(risk.DailyLimit))
	if risk.DeficitAfter > 0 {
		text += "\nНе хватит до дохода: " + formatMoney(risk.DeficitAfter) + "."
	}
	return text
}

// A new or changed warning requires a fresh explicit confirmation.
func expenseRiskNeedsRefresh(previous, fresh service.ExpenseRisk, previousBalance, freshBalance int64) bool {
	return (fresh.Exceeded || previous.Exceeded) &&
		(fresh != previous || freshBalance != previousBalance)
}
