// Package region maps Cloudflare colo / source tags to ISO region codes.
package region

import (
	"regexp"
	"sort"
	"strings"
)

// Names maps region codes to Chinese display names.
var Names = map[string]string{
	"JP": "日本", "US": "美国", "HK": "香港", "SG": "新加坡", "KR": "韩国", "TW": "台湾",
	"DE": "德国", "GB": "英国", "FR": "法国", "NL": "荷兰", "AU": "澳大利亚", "CA": "加拿大",
	"IN": "印度", "BR": "巴西", "ZA": "南非", "IT": "意大利", "ES": "西班牙", "SE": "瑞典",
	"PL": "波兰", "CH": "瑞士", "AT": "奥地利", "BE": "比利时", "IE": "爱尔兰", "FI": "芬兰",
	"NO": "挪威", "DK": "丹麦", "RU": "俄罗斯", "AE": "阿联酋", "IL": "以色列", "MX": "墨西哥",
	"AR": "阿根廷", "CL": "智利", "ID": "印尼", "MY": "马来西亚", "TH": "泰国", "VN": "越南",
	"PH": "菲律宾", "TR": "土耳其", "SA": "沙特", "EG": "埃及", "NG": "尼日利亚", "KE": "肯尼亚",
	"NZ": "新西兰", "PT": "葡萄牙", "CZ": "捷克", "RO": "罗马尼亚", "UA": "乌克兰", "KZ": "哈萨克斯坦",
	"PK": "巴基斯坦", "BD": "孟加拉国", "LK": "斯里兰卡", "MO": "澳门", "CN": "中国", "CO": "哥伦比亚",
	"PE": "秘鲁", "CR": "哥斯达黎加", "PA": "巴拿马", "UY": "乌拉圭", "QA": "卡塔尔", "KW": "科威特",
	"BH": "巴林", "OM": "阿曼", "JO": "约旦", "MA": "摩洛哥", "SK": "斯洛伐克", "HU": "匈牙利",
	"BG": "保加利亚", "GR": "希腊", "HR": "克罗地亚", "SI": "斯洛文尼亚", "RS": "塞尔维亚", "LT": "立陶宛",
	"LV": "拉脱维亚", "EE": "爱沙尼亚", "LU": "卢森堡", "IS": "冰岛", "CY": "塞浦路斯", "MT": "马耳他",
	"GE": "格鲁吉亚", "AM": "亚美尼亚", "AZ": "阿塞拜疆", "UZ": "乌兹别克斯坦", "MN": "蒙古", "NP": "尼泊尔",
	"MM": "缅甸", "KH": "柬埔寨", "LA": "老挝", "BN": "文莱", "FJ": "斐济", "GU": "关岛",
	"PR": "波多黎各", "OT": "其他",
}

// colos maps Cloudflare IATA colo codes to region codes.
var colos = map[string]string{
	// Japan
	"NRT": "JP", "HND": "JP", "KIX": "JP", "ITM": "JP", "NGO": "JP", "FUK": "JP", "CTS": "JP", "OKA": "JP",
	// Korea
	"ICN": "KR", "GMP": "KR",
	// Asia-Pacific
	"HKG": "HK", "TPE": "TW", "KHH": "TW", "SIN": "SG", "KUL": "MY", "BKK": "TH",
	"SGN": "VN", "HAN": "VN", "DAD": "VN", "CGK": "ID", "SUB": "ID", "MNL": "PH", "CEB": "PH",
	"BOM": "IN", "DEL": "IN", "BLR": "IN", "MAA": "IN", "CCU": "IN", "HYD": "IN", "AMD": "IN", "COK": "IN", "PNQ": "IN",
	"SYD": "AU", "MEL": "AU", "BNE": "AU", "PER": "AU", "ADL": "AU", "CBR": "AU", "HBA": "AU", "OOL": "AU",
	"AKL": "NZ", "WLG": "NZ", "CHC": "NZ",
	// United States
	"LAX": "US", "SJC": "US", "SFO": "US", "SEA": "US", "PDX": "US", "LAS": "US", "PHX": "US", "DEN": "US",
	"DFW": "US", "IAH": "US", "AUS": "US", "SAT": "US", "ORD": "US", "MDW": "US", "DTW": "US", "MSP": "US",
	"ATL": "US", "MIA": "US", "MCO": "US", "TPA": "US", "CLT": "US", "RDU": "US", "IAD": "US", "DCA": "US",
	"BWI": "US", "EWR": "US", "JFK": "US", "BOS": "US", "BUF": "US", "PIT": "US", "CLE": "US", "CVG": "US",
	"IND": "US", "BNA": "US", "MEM": "US", "MSY": "US", "SLC": "US", "BOI": "US", "ABQ": "US", "TUS": "US",
	"OKC": "US", "OMA": "US", "MCI": "US", "STL": "US", "BHM": "US", "JAX": "US", "RIC": "US", "ORF": "US",
	"BDL": "US", "PVD": "US", "MKE": "US", "GRR": "US", "CMH": "US", "DAY": "US", "LIT": "US", "TUL": "US",
	"RNO": "US", "FAT": "US", "SBA": "US", "SAN": "US", "SMF": "US", "SNA": "US", "ONT": "US", "PSP": "US",
	"ANC": "US", "HNL": "US", "OGG": "US", "KOA": "US", "ELP": "US", "LBB": "US", "MAF": "US", "SAV": "US",
	"CHS": "US", "GSO": "US",
	// Canada
	"YYZ": "CA", "YVR": "CA", "YUL": "CA", "YYC": "CA", "YEG": "CA", "YOW": "CA", "YQB": "CA", "YHZ": "CA", "YWG": "CA",
	// Europe
	"FRA": "DE", "MUC": "DE", "BER": "DE", "DUS": "DE", "HAM": "DE", "STR": "DE", "CGN": "DE", "LEJ": "DE", "NUE": "DE",
	"LHR": "GB", "LGW": "GB", "MAN": "GB", "EDI": "GB", "BHX": "GB", "LPL": "GB", "STN": "GB", "LTN": "GB", "BRS": "GB", "GLA": "GB",
	"CDG": "FR", "ORY": "FR", "MRS": "FR", "LYS": "FR", "NCE": "FR", "TLS": "FR",
	"AMS": "NL", "BRU": "BE", "ZRH": "CH", "GVA": "CH", "VIE": "AT", "MXP": "IT", "FCO": "IT", "VCE": "IT", "NAP": "IT", "BLQ": "IT",
	"MAD": "ES", "BCN": "ES", "AGP": "ES", "VLC": "ES", "LIS": "PT", "OPO": "PT", "DUB": "IE",
	"ARN": "SE", "GOT": "SE", "OSL": "NO", "BGO": "NO", "CPH": "DK", "HEL": "FI",
	"WAW": "PL", "KRK": "PL", "PRG": "CZ", "BTS": "SK", "BUD": "HU", "OTP": "RO", "SOF": "BG", "ATH": "GR",
	"ZAG": "HR", "LJU": "SI", "BEG": "RS", "VNO": "LT", "RIX": "LV", "TLL": "EE", "LUX": "LU", "KEF": "IS", "LCA": "CY", "MLA": "MT",
	// Turkey / Russia / Ukraine
	"IST": "TR", "SAW": "TR", "ADB": "TR", "DME": "RU", "SVO": "RU", "LED": "RU", "KBP": "UA",
	// Middle East / Africa
	"DXB": "AE", "AUH": "AE", "RUH": "SA", "JED": "SA", "DMM": "SA", "TLV": "IL", "DOH": "QA", "KWI": "KW",
	"BAH": "BH", "MCT": "OM", "AMM": "JO", "CAI": "EG", "JNB": "ZA", "CPT": "ZA", "DUR": "ZA", "LOS": "NG",
	"ABV": "NG", "NBO": "KE", "ADD": "ET", "CMN": "MA", "TUN": "TN", "ALG": "DZ", "DAR": "TZ", "ACC": "GH", "MRU": "MU",
	// Americas
	"GRU": "BR", "GIG": "BR", "CWB": "BR", "POA": "BR", "FOR": "BR", "BSB": "BR", "MEX": "MX", "QRO": "MX", "MTY": "MX",
	"EZE": "AR", "AEP": "AR", "SCL": "CL", "BOG": "CO", "LIM": "PE", "SJO": "CR", "PTY": "PA", "UIO": "EC", "MVD": "UY",
	"VVI": "BO", "ASU": "PY",
}

var (
	upperTokenRe = regexp.MustCompile(`(?:^|[^A-Za-z])([A-Z]{2,3})(?:$|[^A-Za-z])`)
	// longest Chinese region names first
	cnNames []cnName
)

type cnName struct {
	code string
	name string
}

func init() {
	for code, name := range Names {
		if code == "OT" {
			continue
		}
		cnNames = append(cnNames, cnName{code, name})
	}
	sort.Slice(cnNames, func(i, j int) bool {
		if len(cnNames[i].name) != len(cnNames[j].name) {
			return len(cnNames[i].name) > len(cnNames[j].name)
		}
		return cnNames[i].name < cnNames[j].name
	})
}

// Name returns the Chinese display name for a region code.
func Name(code string) string {
	if code == "" {
		return Names["OT"]
	}
	if n, ok := Names[code]; ok {
		return n
	}
	return code
}

// Valid reports whether code is a known region code (or "OT").
func Valid(code string) bool {
	_, ok := Names[strings.ToUpper(code)]
	return ok
}

// FromColo resolves a Cloudflare colo/IATA code to a region code.
func FromColo(colo string) string {
	colo = strings.ToUpper(strings.TrimSpace(colo))
	if len(colo) > 3 {
		// Accept a full cf-ray value like "8a1b2c-HKG".
		if i := strings.LastIndex(colo, "-"); i >= 0 {
			colo = colo[i+1:]
		}
	}
	if code, ok := colos[colo]; ok {
		return code
	}
	return ""
}

// FromTag extracts a region code and carrier hint from a source line tag.
func FromTag(tag string) (string, string) {
	if tag == "" {
		return "", ""
	}
	carrier := ""
	switch {
	case strings.Contains(tag, "电信"):
		carrier = "电信"
	case strings.Contains(tag, "联通"):
		carrier = "联通"
	case strings.Contains(tag, "移动"):
		carrier = "移动"
	case strings.Contains(tag, "广电"):
		carrier = "广电"
	}

	if code := flagCode(tag); code != "" {
		if _, ok := Names[code]; ok {
			return code, carrier
		}
	}
	for _, cn := range cnNames {
		if strings.Contains(tag, cn.name) {
			return cn.code, carrier
		}
	}
	tokens := upperTokens(tag)
	for _, tok := range tokens {
		if _, ok := Names[tok]; ok && tok != "OT" {
			return tok, carrier
		}
	}
	for _, tok := range tokens {
		if code, ok := colos[tok]; ok {
			return code, carrier
		}
	}
	return "", carrier
}

func upperTokens(tag string) []string {
	m := upperTokenRe.FindAllStringSubmatch(tag, -1)
	out := make([]string, 0, len(m))
	for _, x := range m {
		if len(x) > 1 {
			out = append(out, x[1])
		}
	}
	return out
}

func flagCode(s string) string {
	runes := []rune(s)
	for i := 0; i+1 < len(runes); i++ {
		a, b := runes[i], runes[i+1]
		if a >= 0x1F1E6 && a <= 0x1F1FF && b >= 0x1F1E6 && b <= 0x1F1FF {
			return string(rune('A'+a-0x1F1E6)) + string(rune('A'+b-0x1F1E6))
		}
	}
	return ""
}
