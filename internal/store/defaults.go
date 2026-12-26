package store

import (
	"fmt"

	"cf-best-ip/internal/model"
)

// DefaultSources returns the built-in source list, mirroring the reference
// ym-cfip aggregator sources (ipv4, ipv6, domain, relay and warp pools).
func DefaultSources() []model.Source {
	type def struct {
		name, group, format, region string
		urls                        []string
	}
	defs := []def{
		{"实测源 · 高速优选", "实测", "list", "", []string{"https://ips.gaoji.uk/best_ips.txt", "https://raw.githubusercontent.com/svip-s/cloudflare_ip/refs/heads/main/best_ips.txt"}},
		{"实测源 · 全部可用", "实测", "list", "", []string{"https://ips.gaoji.uk/full_ips.txt", "https://raw.githubusercontent.com/svip-s/cloudflare_ip/refs/heads/main/full_ips.txt"}},
		{"微测优选", "优选", "list", "", []string{"https://bestcf.tools12345.com/wetest/ipv4.txt", "https://bestcf.pages.dev/wetest/ipv4.txt", "https://raw.githubusercontent.com/gshtwy/CF-DNS-Clone/refs/heads/main/wetest-cloudflare-v4.txt"}},
		{"CFYes 优选", "优选", "list", "", []string{"https://bestcf.tools12345.com/cfyes/ipv4.txt"}},
		{"麒麟优选", "优选", "list", "", []string{"https://bestcf.tools12345.com/uouin/all.txt"}},
		{"CM 优选", "优选", "list", "", []string{"https://bestcf.tools12345.com/cmliu/all.txt"}},
		{"CM 优选 2", "优选", "list", "", []string{"https://bestcf.tools12345.com/cmliu2/all.txt"}},
		{"辣椒优选", "优选", "list", "", []string{"https://bestcf.tools12345.com/lajiao/all.txt"}},
		{"洛璃优选", "优选", "list", "", []string{"https://bestcf.tools12345.com/luoli/all.txt"}},
		{"Mia 优选", "优选", "list", "", []string{"https://bestcf.tools12345.com/xinyitang3/ipv4.txt"}},
		{"天诚优选", "优选", "list", "", []string{"https://bestcf.tools12345.com/tiancheng/all.txt"}},
		{"天诚优选 2", "优选", "list", "", []string{"https://bestcf.tools12345.com/tiancheng2/all.txt"}},
		{"vvHan 优选", "优选", "list", "", []string{"https://bestcf.tools12345.com/vvhan/ipv4.txt"}},
		{"NiREvil 优选", "优选", "list", "", []string{"https://bestcf.tools12345.com/nirevil/ipv4.txt"}},
		{"S5 公益", "优选", "list", "", []string{"https://bestcf.pages.dev/s5gy/all.txt"}},
		{"Joname 优选", "优选", "list", "", []string{"https://raw.githubusercontent.com/joname1/BestCFip/refs/heads/main/ipv4.txt"}},
		{"辣子鸡优选", "优选", "list", "", []string{"https://bestcf.pages.dev/lzj/all.txt"}},
		{"Kristi 优选", "优选", "list", "", []string{"https://bestcf.pages.dev/kristi/all.txt"}},
		{"MJZ 优选", "优选", "list", "", []string{"https://cf.junzhen.qzz.io/best_ips.txt"}},
		{"love-ztm 优选", "优选", "list", "", []string{"https://raw.githubusercontent.com/love-ztm/cfip/refs/heads/main/best_ips.txt"}},
		{"yuanxiawan 优选", "优选", "list", "", []string{"https://raw.githubusercontent.com/yuanxiawan/cfipv4db/refs/heads/main/cfip.txt"}},
		{"ahang39 优选", "优选", "list", "", []string{"https://raw.githubusercontent.com/ahang39/router/refs/heads/main/all.txt"}},
		{"Lancelot 扫描", "优选", "list", "", []string{"https://raw.githubusercontent.com/LancelotRar/best-cf-ips/main/best-cf-ip-scanned-top100.txt"}},
		{"luckyops 测速", "优选", "list", "", []string{"https://raw.githubusercontent.com/luckyops/cf-pool/main/add.txt"}},
		{"CFYes IPv6", "IPv6", "ipv6", "", []string{"https://bestcf.tools12345.com/cfyes/ipv6.txt"}},
		{"vvHan IPv6", "IPv6", "ipv6", "", []string{"https://bestcf.tools12345.com/vvhan/ipv6.txt"}},
		{"微测 IPv6", "IPv6", "ipv6", "", []string{"https://www.wetest.vip/page/cloudflare/address_v6.html"}},
		{"NiREvil IPv6", "IPv6", "ipv6", "", []string{"https://bestcf.tools12345.com/nirevil/ipv6.txt"}},
		{"Joname IPv6", "IPv6", "ipv6", "", []string{"https://raw.githubusercontent.com/joname1/BestCFip/refs/heads/main/ipv6.txt"}},
		{"MingYu IPv6", "IPv6", "ipv6", "", []string{"https://raw.githubusercontent.com/ymyuuu/IPDB/refs/heads/main/BestCF/bestcfv6.txt"}},
		{"优选域名（svip-s）", "域名", "domain", "", []string{"https://raw.githubusercontent.com/svip-s/cloudflare_ip/refs/heads/main/domain.txt"}},
		{"优选域名（BestCF 全量）", "域名", "domain", "", []string{"https://bestcf.tools12345.com/domain/all.txt"}},
		{"优选域名（BestCF 亚洲）", "域名", "domain", "", []string{"https://bestcf.tools12345.com/domain/Domain-Asia.txt"}},
		{"优选域名（cf-nodes）", "域名", "domain", "", []string{"https://raw.githubusercontent.com/wukan1986/cf-nodes/main/best_domains.txt"}},
		{"优选域名（cmliu 官方）", "域名", "domain", "", []string{"https://raw.githubusercontent.com/cmliu/CF-Pages-BestCF/main/cf_domains.txt"}},
		{"优选域名（BestCF 高访问量）", "域名", "domain", "", []string{"https://bestcf.tools12345.com/domain/Domain-TOP.txt"}},
		{"优选域名（甬哥）", "域名", "domain", "", []string{"https://bestcf.pages.dev/domain/ygkkk/all.txt"}},
		{"优选域名（秋名山）", "域名", "domain", "", []string{"https://bestcf.pages.dev/domain/qms/all.txt"}},
		{"优选域名（Senflare）", "域名", "domain", "", []string{"https://bestcf.pages.dev/domain/senflare/all.txt"}},
		{"优选域名（IRCF）", "域名", "domain", "", []string{"https://bestcf.pages.dev/domain/ircf/all.txt"}},
		{"中转IP · CM打包", "中转", "zipcm", "", []string{"https://zip.cm.edu.kg/all.txt"}},
		{"中转IP · IPDB优选", "中转", "ipdb", "", []string{"https://ipdb.api.030101.xyz/?type=bestproxy&country=true"}},
		{"中转IP · 天诚实测", "中转", "autosub", "", []string{"https://api.soso.sryze.cc/AutoSubFBot.txt"}},
		{"中转IP · NiREvil每日池", "中转", "baregeo", "", []string{"https://raw.githubusercontent.com/arynsr/proxyip-daily/main/proxy-ips.txt"}},
		{"中转IP · 万物社区 · CA", "中转", "barecc", "CA", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/CA.txt"}},
		{"中转IP · 万物社区 · CH", "中转", "barecc", "CH", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/CH.txt"}},
		{"中转IP · 万物社区 · DE", "中转", "barecc", "DE", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/DE.txt"}},
		{"中转IP · 万物社区 · FI", "中转", "barecc", "FI", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/FI.txt"}},
		{"中转IP · 万物社区 · FR", "中转", "barecc", "FR", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/FR.txt"}},
		{"中转IP · 万物社区 · GB", "中转", "barecc", "GB", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/GB.txt"}},
		{"中转IP · 万物社区 · HK", "中转", "barecc", "HK", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/HK.txt"}},
		{"中转IP · 万物社区 · IN", "中转", "barecc", "IN", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/IN.txt"}},
		{"中转IP · 万物社区 · JP", "中转", "barecc", "JP", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/JP.txt"}},
		{"中转IP · 万物社区 · KR", "中转", "barecc", "KR", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/KR.txt"}},
		{"中转IP · 万物社区 · LV", "中转", "barecc", "LV", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/LV.txt"}},
		{"中转IP · 万物社区 · NL", "中转", "barecc", "NL", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/NL.txt"}},
		{"中转IP · 万物社区 · PL", "中转", "barecc", "PL", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/PL.txt"}},
		{"中转IP · 万物社区 · RU", "中转", "barecc", "RU", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/RU.txt"}},
		{"中转IP · 万物社区 · SE", "中转", "barecc", "SE", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/SE.txt"}},
		{"中转IP · 万物社区 · SG", "中转", "barecc", "SG", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/SG.txt"}},
		{"中转IP · 万物社区 · TW", "中转", "barecc", "TW", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/TW.txt"}},
		{"中转IP · 万物社区 · US", "中转", "barecc", "US", []string{"https://raw.githubusercontent.com/wanwushequ/ProxyIP/main/US.txt"}},
		{"中转IP · CB验证", "中转", "cbjson", "", []string{"https://raw.githubusercontent.com/CB-X2-Jun/cf-proxyip-lists/main/public/proxyips.json"}},
		{"中转IP · 千启聚合", "中转", "qianqi", "", []string{"https://raw.githubusercontent.com/qianqikang900-lang/proxyip/main/proxyip.txt"}},
		{"中转IP · RX扫描 · AE", "中转", "rxcsv", "AE", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_AE.txt"}},
		{"中转IP · RX扫描 · AM", "中转", "rxcsv", "AM", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_AM.txt"}},
		{"中转IP · RX扫描 · AR", "中转", "rxcsv", "AR", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_AR.txt"}},
		{"中转IP · RX扫描 · AT", "中转", "rxcsv", "AT", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_AT.txt"}},
		{"中转IP · RX扫描 · AU", "中转", "rxcsv", "AU", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_AU.txt"}},
		{"中转IP · RX扫描 · BE", "中转", "rxcsv", "BE", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_BE.txt"}},
		{"中转IP · RX扫描 · BG", "中转", "rxcsv", "BG", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_BG.txt"}},
		{"中转IP · RX扫描 · BR", "中转", "rxcsv", "BR", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_BR.txt"}},
		{"中转IP · RX扫描 · CA", "中转", "rxcsv", "CA", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_CA.txt"}},
		{"中转IP · RX扫描 · CH", "中转", "rxcsv", "CH", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_CH.txt"}},
		{"中转IP · RX扫描 · CN", "中转", "rxcsv", "CN", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_CN.txt"}},
		{"中转IP · RX扫描 · CY", "中转", "rxcsv", "CY", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_CY.txt"}},
		{"中转IP · RX扫描 · CZ", "中转", "rxcsv", "CZ", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_CZ.txt"}},
		{"中转IP · RX扫描 · DE", "中转", "rxcsv", "DE", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_DE.txt"}},
		{"中转IP · RX扫描 · DK", "中转", "rxcsv", "DK", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_DK.txt"}},
		{"中转IP · RX扫描 · EE", "中转", "rxcsv", "EE", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_EE.txt"}},
		{"中转IP · RX扫描 · ES", "中转", "rxcsv", "ES", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_ES.txt"}},
		{"中转IP · RX扫描 · FI", "中转", "rxcsv", "FI", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_FI.txt"}},
		{"中转IP · RX扫描 · FR", "中转", "rxcsv", "FR", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_FR.txt"}},
		{"中转IP · RX扫描 · GB", "中转", "rxcsv", "GB", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_GB.txt"}},
		{"中转IP · RX扫描 · HK", "中转", "rxcsv", "HK", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_HK.txt"}},
		{"中转IP · RX扫描 · HU", "中转", "rxcsv", "HU", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_HU.txt"}},
		{"中转IP · RX扫描 · ID", "中转", "rxcsv", "ID", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_ID.txt"}},
		{"中转IP · RX扫描 · IE", "中转", "rxcsv", "IE", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_IE.txt"}},
		{"中转IP · RX扫描 · IN", "中转", "rxcsv", "IN", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_IN.txt"}},
		{"中转IP · RX扫描 · IR", "中转", "rxcsv", "IR", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_IR.txt"}},
		{"中转IP · RX扫描 · IT", "中转", "rxcsv", "IT", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_IT.txt"}},
		{"中转IP · RX扫描 · JP", "中转", "rxcsv", "JP", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_JP.txt"}},
		{"中转IP · RX扫描 · KR", "中转", "rxcsv", "KR", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_KR.txt"}},
		{"中转IP · RX扫描 · KZ", "中转", "rxcsv", "KZ", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_KZ.txt"}},
		{"中转IP · RX扫描 · LT", "中转", "rxcsv", "LT", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_LT.txt"}},
		{"中转IP · RX扫描 · LV", "中转", "rxcsv", "LV", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_LV.txt"}},
		{"中转IP · RX扫描 · MD", "中转", "rxcsv", "MD", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_MD.txt"}},
		{"中转IP · RX扫描 · MU", "中转", "rxcsv", "MU", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_MU.txt"}},
		{"中转IP · RX扫描 · MX", "中转", "rxcsv", "MX", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_MX.txt"}},
		{"中转IP · RX扫描 · MY", "中转", "rxcsv", "MY", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_MY.txt"}},
		{"中转IP · RX扫描 · NL", "中转", "rxcsv", "NL", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_NL.txt"}},
		{"中转IP · RX扫描 · NZ", "中转", "rxcsv", "NZ", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_NZ.txt"}},
		{"中转IP · RX扫描 · PH", "中转", "rxcsv", "PH", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_PH.txt"}},
		{"中转IP · RX扫描 · PL", "中转", "rxcsv", "PL", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_PL.txt"}},
		{"中转IP · RX扫描 · PT", "中转", "rxcsv", "PT", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_PT.txt"}},
		{"中转IP · RX扫描 · RO", "中转", "rxcsv", "RO", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_RO.txt"}},
		{"中转IP · RX扫描 · RS", "中转", "rxcsv", "RS", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_RS.txt"}},
		{"中转IP · RX扫描 · RU", "中转", "rxcsv", "RU", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_RU.txt"}},
		{"中转IP · RX扫描 · SE", "中转", "rxcsv", "SE", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_SE.txt"}},
		{"中转IP · RX扫描 · SG", "中转", "rxcsv", "SG", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_SG.txt"}},
		{"中转IP · RX扫描 · SK", "中转", "rxcsv", "SK", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_SK.txt"}},
		{"中转IP · RX扫描 · TH", "中转", "rxcsv", "TH", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_TH.txt"}},
		{"中转IP · RX扫描 · TR", "中转", "rxcsv", "TR", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_TR.txt"}},
		{"中转IP · RX扫描 · TW", "中转", "rxcsv", "TW", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_TW.txt"}},
		{"中转IP · RX扫描 · UA", "中转", "rxcsv", "UA", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_UA.txt"}},
		{"中转IP · RX扫描 · US", "中转", "rxcsv", "US", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_US.txt"}},
		{"中转IP · RX扫描 · VN", "中转", "rxcsv", "VN", []string{"https://raw.githubusercontent.com/rxsweet/scan-proxyip/Master/proxy-scaner/proxy_list/proxyList_VN.txt"}},
		{"中转IP · LeilaoMi · US", "中转", "barecc", "US", []string{"https://raw.githubusercontent.com/LeilaoMi/cf-proxyip-us/main/docs/all.txt"}},
		{"中转IP · Emilia验证", "中转", "emilia", "", []string{"https://raw.githubusercontent.com/papapapapdelesia/Emilia/main/Data/alive.txt"}},
		{"中转IP · Farel扫描", "中转", "farel", "", []string{"https://raw.githubusercontent.com/FarelRA/proxyip-tracker/main/result/ips.csv"}},
		{"中转IP · 美国家宽 · US", "中转", "barecc", "US", []string{"https://raw.githubusercontent.com/wshdliu/cf-us-residential-edgetunnel/main/output/proxyip.txt"}},
		{"中转IP · Wwuyi", "中转", "wwuyi", "", []string{"https://raw.githubusercontent.com/Wwuyi123/CF-Proxyip/main/ips_with_country/all_ips_with_country.txt"}},
		{"中转IP · IPDB全量", "中转", "baregeo", "", []string{"https://ipdb.api.030101.xyz/?type=proxy&country=true"}},
		{"WARP优选（BestCF）", "WARP", "warp", "", []string{"https://bestcf.tools12345.com/WARP/WARP-MINI-443.txt"}},
		{"WARP优选 2（BestCF）", "WARP", "warp", "", []string{"https://bestcf.tools12345.com/WARP/WARP-MINI.txt"}},
	}
	out := make([]model.Source, 0, len(defs))
	for i, d := range defs {
		for j, u := range d.urls {
			id := fmt.Sprintf("s%03d", i+1)
			if len(d.urls) > 1 {
				id = fmt.Sprintf("s%03d_%d", i+1, j+1)
			}
			typ, group := model.SourceCDN, d.group
			if d.group == "中转" {
				typ, group = model.SourceRelay, "ProxyIP"
			}
			out = append(out, model.Source{
				ID: id, Name: d.name, URL: u, Type: typ, Group: group, Format: d.format, Region: d.region, Enabled: true,
			})
		}
	}
	return out
}
