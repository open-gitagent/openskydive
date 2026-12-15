// The lists of values the bank app's popups search.

package main

import "fmt"

// The lists' rows. Bank names repeat on purpose: a bank is told apart by
// its number and its country, as in the ERP. A name search's first page
// shows a bank of the same name and country before 021000021, so a pick by
// the name alone lands on the wrong row, and one of that name (021000018)
// is past the first page of a search by the name's start.

var countries = [][]string{
	{"Argentina", "AR"}, {"Australia", "AU"}, {"Austria", "AT"}, {"Belgium", "BE"}, {"Brazil", "BR"}, {"Canada", "CA"},
	{"China", "CN"}, {"Denmark", "DK"}, {"France", "FR"}, {"Germany", "DE"}, {"India", "IN"}, {"Ireland", "IE"},
	{"Italy", "IT"}, {"Japan", "JP"}, {"Mexico", "MX"}, {"Netherlands", "NL"}, {"New Zealand", "NZ"}, {"Norway", "NO"},
	{"Singapore", "SG"}, {"South Africa", "ZA"}, {"Spain", "ES"}, {"Sweden", "SE"}, {"Switzerland", "CH"},
	{"United Arab Emirates", "AE"}, {"United Kingdom", "GB"}, {"United States", "US"},
}

var banks = [][]string{
	{"XB National", "021000020", "United States"},
	{"XB National", "021000021", "United States"},
	{"XB NATIONAL", "609242", "United Kingdom"},
	{"XB Union", "322271627", "United States"},
	{"XB Union National", "044000037", "United States"},
	{"XB National", "000327271", "Canada"},
	{"XB National Union", "021000022", "United States"},
	{"XB NATIONAL UNION BANK", "0070013", "India"},
	{"XB National Securities", "026009593", "United States"},
	{"XB National", "212200", "Australia"},
	{"XB Union Bank", "111000614", "United States"},
	{"XB NATIONAL", "50110800", "Germany"},
	{"XB National Trust", "071000013", "United States"},
	{"XB National", "000312345", "Canada"},
	{"XB Union National", "609243", "United Kingdom"},
	{"XB National", "7153", "Singapore"},
	{"XB National Private Bank", "021000089", "United States"},
	{"XB National", "021000018", "United States"},
	{"XBN Bank of Commerce", "0001", "Japan"},
	{"Example National Bank", "011000015", "United States"},
	{"Example National Bank", "200000", "United Kingdom"},
	{"Example Savings Bank", "091000019", "United States"},
	{"First Example Trust", "061000104", "United States"},
	{"Harbor Savings Bank", "211274450", "United States"},
	{"Harbor Savings Bank", "000312346", "Canada"},
	{"Northern Example Bank", "071000152", "United States"},
	{"Northern Example Bank", "6000", "Norway"},
}

// branchesOf are a bank's branches: its main ones, and for the banks a
// recording uses, near-duplicate names too.
func branchesOf(number string) [][]string {
	names := []string{"Main Branch", "Downtown", "Airport", "City Centre"}
	if number == "021000021" || number == "000312345" {
		names = append(names, "Main Street", "Main Street East", "Main Street West", "Midtown", "Midtown North")
	}
	out := make([][]string, len(names))
	for i, n := range names {
		out[i] = []string{n, fmt.Sprintf("%s-%03d", number, i+1), number}
	}
	return out
}

var currencies = [][]string{
	{"AED", "UAE Dirham"}, {"ARS", "Argentine Peso"}, {"AUD", "Australian Dollar"}, {"BRL", "Brazilian Real"},
	{"CAD", "Canadian Dollar"}, {"CHF", "Swiss Franc"}, {"CNY", "Yuan Renminbi"}, {"DKK", "Danish Krone"},
	{"EUR", "Euro"}, {"GBP", "Pound Sterling"}, {"INR", "Indian Rupee"}, {"JPY", "Yen"}, {"MXN", "Mexican Peso"},
	{"NOK", "Norwegian Krone"}, {"NZD", "New Zealand Dollar"}, {"SEK", "Swedish Krona"}, {"SGD", "Singapore Dollar"},
	{"USD", "US Dollar"}, {"ZAR", "Rand"},
}

var accountTypes = [][]string{{"Checking", "A checking account"}, {"Savings", "A savings account"},
	{"Money Market", "A money market account"}, {"Payroll", "An account for payroll"}, {"Other", "Any other account"}}

var legalEntities = [][]string{{"Example Holdings Inc", "US"}, {"Example Operations Ltd", "GB"}, {"Example Canada Corp", "CA"},
	{"Example India Pvt Ltd", "IN"}, {"Example Pacific Pty Ltd", "AU"}}

// segments are the GL account's parts: COMPANY.ACCOUNT.OFFICE.TEAM.INTERCOMPANY.UNIT.
var segments = map[string][][]string{
	"company":      {{"01", "Example Holdings"}, {"02", "Example Operations"}, {"03", "Example Canada"}, {"04", "Example India"}},
	"account":      {{"1110", "Cash"}, {"1120", "Cash Clearing"}, {"1130", "Bank Charges"}, {"1140", "Foreign Exchange Gain"}, {"1150", "Interest Earned"}},
	"office":       {{"100", "Head Office"}, {"200", "East Office"}, {"300", "West Office"}},
	"team":         {{"000", "None"}, {"110", "Treasury"}, {"120", "Payables"}, {"130", "Receivables"}},
	"intercompany": {{"000", "None"}, {"01", "Example Holdings"}, {"02", "Example Operations"}},
	"unit":         {{"000", "None"}, {"10", "Retail"}, {"20", "Wholesale"}},
}

// lists are the popups' lists by name.
var lists = func() map[string]list {
	m := map[string]list{
		"country":      {Title: "Country", Columns: []string{"Country", "Country Code"}, Rows: countries, bank: -1},
		"bank":         {Title: "Bank Name", Columns: []string{"Bank Name", "Bank Number", "Country"}, Rows: banks, bank: -1},
		"currency":     {Title: "Currency", Columns: []string{"Currency Code", "Name"}, Rows: currencies, bank: -1},
		"account_type": {Title: "Account Type", Columns: []string{"Account Type", "Description"}, Rows: accountTypes, bank: -1},
		"legal_entity": {Title: "Legal Entity Name", Columns: []string{"Legal Entity Name", "Country Code"}, Rows: legalEntities, bank: -1},
	}
	var branches [][]string
	for _, b := range banks {
		branches = append(branches, branchesOf(b[1])...)
	}
	m["branch"] = list{Title: "Branch Name", Columns: []string{"Branch Name", "Branch Number", "Bank Number"}, Rows: branches, bank: 2}
	titles := map[string]string{"company": "Company", "account": "Account", "office": "Office", "team": "Team", "intercompany": "Intercompany", "unit": "Unit"}
	for k, rows := range segments {
		m[k] = list{Title: titles[k], Columns: []string{titles[k], "Description"}, Rows: rows, bank: -1}
	}
	return m
}()
