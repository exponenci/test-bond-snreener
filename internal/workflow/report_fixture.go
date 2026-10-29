package workflow

import "time"

const ReportFixtureVersion = "m7b-two-account-synthetic-v1"

// These are invented examples, never owner exports. Account B deliberately differs from its broker cash snapshot.
const syntheticStatementCSV = "account_ref,event_ref,version,supersedes,kind,instrument_ref,units,cash_kopecks,principal_per_unit_kopecks,currency,effective_at,published_at,transfer_ref\n" +
	"synthetic-account-a,report-deposit-a,1,,DEPOSIT,,0,190076,0,RUB,2026-09-30T09:00:00Z,2026-09-30T09:00:00Z,\n" +
	"synthetic-account-b,report-deposit-b,1,,DEPOSIT,,0,100000,0,RUB,2026-09-30T09:00:00Z,2026-09-30T09:00:00Z,\n"

const syntheticOpeningCSV = "account_ref,opening_at,cash_kopecks,complete,instrument_ref,lot_event_ref,acquired_at,units,basis_kopecks,principal_per_unit_kopecks\n" +
	"synthetic-account-a,2026-09-01T00:00:00Z,12000000,true,,,,,,\n" +
	"synthetic-account-b,2026-09-01T00:00:00Z,0,true,,,,,,\n"

var syntheticReportRetrievedAt = time.Date(2026, 10, 28, 10, 2, 0, 0, time.UTC)
