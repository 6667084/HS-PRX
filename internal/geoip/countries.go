package geoip

import "sort"

// CountryEntry represents an ISO 3166-1 alpha-2 country/region entry for manual selection & search.
type CountryEntry struct {
	Code    string `json:"code"`
	NameZH  string `json:"name_zh"`
	NameEN  string `json:"name_en"`
	Flag    string `json:"flag"`
	Popular bool   `json:"popular,omitempty"`
}

type rawCountry struct {
	code    string
	nameZH  string
	nameEN  string
	popular bool
}

var allRawCountries = []rawCountry{
	// Popular proxy regions first
	{"HK", "中国香港", "Hong Kong", true},
	{"JP", "日本", "Japan", true},
	{"SG", "新加坡", "Singapore", true},
	{"US", "美国", "United States", true},
	{"TW", "中国台湾", "Taiwan", true},
	{"KR", "韩国", "South Korea", true},
	{"GB", "英国", "United Kingdom", true},
	{"DE", "德国", "Germany", true},
	{"NL", "荷兰", "Netherlands", true},
	{"FR", "法国", "France", true},
	{"CA", "加拿大", "Canada", true},
	{"AU", "澳大利亚", "Australia", true},
	{"MO", "中国澳门", "Macau", true},
	{"CN", "中国大陆", "China", true},

	// Complete ISO 3166-1 alpha-2 catalog (A-Z)
	{"AD", "安道尔", "Andorra", false},
	{"AE", "阿联酋", "United Arab Emirates", false},
	{"AF", "阿富汗", "Afghanistan", false},
	{"AG", "安提瓜和巴布达", "Antigua and Barbuda", false},
	{"AI", "安圭拉", "Anguilla", false},
	{"AL", "阿尔巴尼亚", "Albania", false},
	{"AM", "亚美尼亚", "Armenia", false},
	{"AO", "安哥拉", "Angola", false},
	{"AQ", "南极洲", "Antarctica", false},
	{"AR", "阿根廷", "Argentina", false},
	{"AS", "美属萨摩亚", "American Samoa", false},
	{"AT", "奥地利", "Austria", false},
	{"AW", "阿鲁巴", "Aruba", false},
	{"AX", "奥兰群岛", "Aland Islands", false},
	{"AZ", "阿塞拜疆", "Azerbaijan", false},
	{"BA", "波斯尼亚和黑塞哥维那", "Bosnia and Herzegovina", false},
	{"BB", "巴巴多斯", "Barbados", false},
	{"BD", "孟加拉国", "Bangladesh", false},
	{"BE", "比利时", "Belgium", false},
	{"BF", "布基纳法索", "Burkina Faso", false},
	{"BG", "保加利亚", "Bulgaria", false},
	{"BH", "巴林", "Bahrain", false},
	{"BI", "布隆迪", "Burundi", false},
	{"BJ", "贝宁", "Benin", false},
	{"BL", "圣巴泰勒米", "Saint Barthelemy", false},
	{"BM", "百慕大", "Bermuda", false},
	{"BN", "文莱", "Brunei", false},
	{"BO", "玻利维亚", "Bolivia", false},
	{"BQ", "荷兰加勒比区", "Caribbean Netherlands", false},
	{"BR", "巴西", "Brazil", false},
	{"BS", "巴哈马", "Bahamas", false},
	{"BT", "不丹", "Bhutan", false},
	{"BV", "布韦岛", "Bouvet Island", false},
	{"BW", "博茨瓦纳", "Botswana", false},
	{"BY", "白俄罗斯", "Belarus", false},
	{"BZ", "伯利兹", "Belize", false},
	{"CC", "科科斯群岛", "Cocos Islands", false},
	{"CD", "刚果民主共和国", "DR Congo", false},
	{"CF", "中非", "Central African Republic", false},
	{"CG", "刚果共和国", "Republic of the Congo", false},
	{"CH", "瑞士", "Switzerland", false},
	{"CI", "科特迪瓦", "Cote d'Ivoire", false},
	{"CK", "库克群岛", "Cook Islands", false},
	{"CL", "智利", "Chile", false},
	{"CM", "喀麦隆", "Cameroon", false},
	{"CO", "哥伦比亚", "Colombia", false},
	{"CR", "哥斯达黎加", "Costa Rica", false},
	{"CU", "古巴", "Cuba", false},
	{"CV", "佛得角", "Cape Verde", false},
	{"CW", "库拉索", "Curacao", false},
	{"CX", "圣诞岛", "Christmas Island", false},
	{"CY", "塞浦路斯", "Cyprus", false},
	{"CZ", "捷克", "Czechia", false},
	{"DJ", "吉布提", "Djibouti", false},
	{"DK", "丹麦", "Denmark", false},
	{"DM", "多米尼克", "Dominica", false},
	{"DO", "多米尼加", "Dominican Republic", false},
	{"DZ", "阿尔及利亚", "Algeria", false},
	{"EC", "厄瓜多尔", "Ecuador", false},
	{"EE", "爱沙尼亚", "Estonia", false},
	{"EG", "埃及", "Egypt", false},
	{"EH", "西撒哈拉", "Western Sahara", false},
	{"ER", "厄立特里亚", "Eritrea", false},
	{"ES", "西班牙", "Spain", false},
	{"ET", "埃塞俄比亚", "Ethiopia", false},
	{"FI", "芬兰", "Finland", false},
	{"FJ", "斐济", "Fiji", false},
	{"FK", "福克兰群岛", "Falkland Islands", false},
	{"FM", "密克罗尼西亚", "Micronesia", false},
	{"FO", "法罗群岛", "Faroe Islands", false},
	{"GA", "加蓬", "Gabon", false},
	{"GD", "格林纳达", "Grenada", false},
	{"GE", "格鲁吉亚", "Georgia", false},
	{"GF", "法属圭亚那", "French Guiana", false},
	{"GG", "根西岛", "Guernsey", false},
	{"GH", "加纳", "Ghana", false},
	{"GI", "直布罗陀", "Gibraltar", false},
	{"GL", "格陵兰", "Greenland", false},
	{"GM", "冈比亚", "Gambia", false},
	{"GN", "几内亚", "Guinea", false},
	{"GP", "瓜德罗普", "Guadeloupe", false},
	{"GQ", "赤道几内亚", "Equatorial Guinea", false},
	{"GR", "希腊", "Greece", false},
	{"GS", "南乔治亚和南桑威奇群岛", "South Georgia", false},
	{"GT", "危地马拉", "Guatemala", false},
	{"GU", "关岛", "Guam", false},
	{"GW", "几内亚比绍", "Guinea-Bissau", false},
	{"GY", "圭亚那", "Guyana", false},
	{"HM", "赫德岛和麦克唐纳群岛", "Heard Island", false},
	{"HN", "洪都拉斯", "Honduras", false},
	{"HR", "克罗地亚", "Croatia", false},
	{"HT", "海地", "Haiti", false},
	{"HU", "匈牙利", "Hungary", false},
	{"ID", "印度尼西亚", "Indonesia", false},
	{"IE", "爱尔兰", "Ireland", false},
	{"IL", "以色列", "Israel", false},
	{"IM", "马恩岛", "Isle of Man", false},
	{"IN", "印度", "India", false},
	{"IO", "英属印度洋领地", "British Indian Ocean Territory", false},
	{"IQ", "伊拉克", "Iraq", false},
	{"IR", "伊朗", "Iran", false},
	{"IS", "冰岛", "Iceland", false},
	{"IT", "意大利", "Italy", false},
	{"JE", "泽西岛", "Jersey", false},
	{"JM", "牙买加", "Jamaica", false},
	{"JO", "约旦", "Jordan", false},
	{"KE", "肯尼亚", "Kenya", false},
	{"KG", "吉尔吉斯斯坦", "Kyrgyzstan", false},
	{"KH", "柬埔寨", "Cambodia", false},
	{"KI", "基里巴斯", "Kiribati", false},
	{"KM", "科摩罗", "Comoros", false},
	{"KN", "圣基茨和尼维斯", "Saint Kitts and Nevis", false},
	{"KP", "朝鲜", "North Korea", false},
	{"KW", "科威特", "Kuwait", false},
	{"KY", "开曼群岛", "Cayman Islands", false},
	{"KZ", "哈萨克斯坦", "Kazakhstan", false},
	{"LA", "老挝", "Laos", false},
	{"LB", "黎巴嫩", "Lebanon", false},
	{"LC", "圣卢西亚", "Saint Lucia", false},
	{"LI", "列支敦士登", "Liechtenstein", false},
	{"LK", "斯里兰卡", "Sri Lanka", false},
	{"LR", "利比里亚", "Liberia", false},
	{"LS", "莱索托", "Lesotho", false},
	{"LT", "立陶宛", "Lithuania", false},
	{"LU", "卢森堡", "Luxembourg", false},
	{"LV", "拉脱维亚", "Latvia", false},
	{"LY", "利比亚", "Libya", false},
	{"MA", "摩洛哥", "Morocco", false},
	{"MC", "摩纳哥", "Monaco", false},
	{"MD", "摩尔多瓦", "Moldova", false},
	{"ME", "黑山", "Montenegro", false},
	{"MF", "法属圣马丁", "Saint Martin", false},
	{"MG", "马达加斯加", "Madagascar", false},
	{"MH", "马绍尔群岛", "Marshall Islands", false},
	{"MK", "北马其顿", "North Macedonia", false},
	{"ML", "马里", "Mali", false},
	{"MM", "缅甸", "Myanmar", false},
	{"MN", "蒙古", "Mongolia", false},
	{"MP", "北马里亚纳群岛", "Northern Mariana Islands", false},
	{"MQ", "马提尼克", "Martinique", false},
	{"MR", "毛里塔尼亚", "Mauritania", false},
	{"MS", "蒙特塞拉特", "Montserrat", false},
	{"MT", "马耳他", "Malta", false},
	{"MU", "毛里求斯", "Mauritius", false},
	{"MV", "马尔代夫", "Maldives", false},
	{"MW", "马拉维", "Malawi", false},
	{"MX", "墨西哥", "Mexico", false},
	{"MY", "马来西亚", "Malaysia", false},
	{"MZ", "莫桑比克", "Mozambique", false},
	{"NA", "纳米比亚", "Namibia", false},
	{"NC", "新喀里多尼亚", "New Caledonia", false},
	{"NE", "尼日尔", "Niger", false},
	{"NF", "诺福克岛", "Norfolk Island", false},
	{"NG", "尼日利亚", "Nigeria", false},
	{"NI", "尼加拉瓜", "Nicaragua", false},
	{"NO", "挪威", "Norway", false},
	{"NP", "尼泊尔", "Nepal", false},
	{"NR", "瑙鲁", "Nauru", false},
	{"NU", "纽埃", "Niue", false},
	{"NZ", "新西兰", "New Zealand", false},
	{"OM", "阿曼", "Oman", false},
	{"PA", "巴拿马", "Panama", false},
	{"PE", "秘鲁", "Peru", false},
	{"PF", "法属波利尼西亚", "French Polynesia", false},
	{"PG", "巴布亚新几内亚", "Papua New Guinea", false},
	{"PH", "菲律宾", "Philippines", false},
	{"PK", "巴基斯坦", "Pakistan", false},
	{"PL", "波兰", "Poland", false},
	{"PM", "圣皮埃尔和密克隆", "Saint Pierre and Miquelon", false},
	{"PN", "皮特凯恩群岛", "Pitcairn Islands", false},
	{"PR", "波多黎各", "Puerto Rico", false},
	{"PS", "巴勒斯坦", "Palestine", false},
	{"PT", "葡萄牙", "Portugal", false},
	{"PW", "帕劳", "Palau", false},
	{"PY", "巴拉圭", "Paraguay", false},
	{"QA", "卡塔尔", "Qatar", false},
	{"RE", "留尼汪", "Reunion", false},
	{"RO", "罗马尼亚", "Romania", false},
	{"RS", "塞尔维亚", "Serbia", false},
	{"RU", "俄罗斯", "Russia", false},
	{"RW", "卢旺达", "Rwanda", false},
	{"SA", "沙特阿拉伯", "Saudi Arabia", false},
	{"SB", "所罗门群岛", "Solomon Islands", false},
	{"SC", "塞舌尔", "Seychelles", false},
	{"SD", "苏丹", "Sudan", false},
	{"SE", "瑞典", "Sweden", false},
	{"SH", "圣赫勒拿", "Saint Helena", false},
	{"SI", "斯洛文尼亚", "Slovenia", false},
	{"SJ", "斯瓦尔巴和扬马延", "Svalbard and Jan Mayen", false},
	{"SK", "斯洛伐克", "Slovakia", false},
	{"SL", "塞拉利昂", "Sierra Leone", false},
	{"SM", "圣马力诺", "San Marino", false},
	{"SN", "塞内加尔", "Senegal", false},
	{"SO", "索马里", "Somalia", false},
	{"SR", "苏里南", "Suriname", false},
	{"SS", "南苏丹", "South Sudan", false},
	{"ST", "圣多美和普林西比", "Sao Tome and Principe", false},
	{"SV", "萨尔瓦多", "El Salvador", false},
	{"SX", "荷属圣马丁", "Sint Maarten", false},
	{"SY", "叙利亚", "Syria", false},
	{"SZ", "斯威士兰", "Eswatini", false},
	{"TC", "特克斯和凯科斯群岛", "Turks and Caicos Islands", false},
	{"TD", "乍得", "Chad", false},
	{"TF", "法属南部领地", "French Southern Territories", false},
	{"TG", "多哥", "Togo", false},
	{"TH", "泰国", "Thailand", false},
	{"TJ", "塔吉克斯坦", "Tajikistan", false},
	{"TK", "托克劳", "Tokelau", false},
	{"TL", "东帝汶", "Timor-Leste", false},
	{"TM", "土库曼斯坦", "Turkmenistan", false},
	{"TN", "突尼斯", "Tunisia", false},
	{"TO", "汤加", "Tonga", false},
	{"TR", "土耳其", "Turkey", false},
	{"TT", "特立尼达和多巴哥", "Trinidad and Tobago", false},
	{"TV", "图瓦卢", "Tuvalu", false},
	{"TZ", "坦桑尼亚", "Tanzania", false},
	{"UA", "乌克兰", "Ukraine", false},
	{"UG", "乌干达", "Uganda", false},
	{"UM", "美国本土外小岛屿", "US Minor Outlying Islands", false},
	{"UY", "乌拉圭", "Uruguay", false},
	{"UZ", "乌兹别克斯坦", "Uzbekistan", false},
	{"VA", "梵蒂冈", "Vatican City", false},
	{"VC", "圣文森特和格林纳丁斯", "Saint Vincent and the Grenadines", false},
	{"VE", "委内瑞拉", "Venezuela", false},
	{"VG", "英属维尔京群岛", "British Virgin Islands", false},
	{"VI", "美属维尔京群岛", "US Virgin Islands", false},
	{"VN", "越南", "Vietnam", false},
	{"VU", "瓦努阿图", "Vanuatu", false},
	{"WF", "瓦利斯和富图纳", "Wallis and Futuna", false},
	{"WS", "萨摩亚", "Samoa", false},
	{"XK", "科索沃", "Kosovo", false},
	{"YE", "也门", "Yemen", false},
	{"YT", "马约特", "Mayotte", false},
	{"ZA", "南非", "South Africa", false},
	{"ZM", "赞比亚", "Zambia", false},
	{"ZW", "津巴布韦", "Zimbabwe", false},
}

var (
	countryNamesZH map[string]string
	countryCatalog []CountryEntry
)

func init() {
	countryNamesZH = make(map[string]string, len(allRawCountries))
	popular := make([]CountryEntry, 0, 16)
	others := make([]CountryEntry, 0, len(allRawCountries))
	seen := make(map[string]struct{}, len(allRawCountries))
	for _, rc := range allRawCountries {
		if _, dup := seen[rc.code]; dup {
			continue
		}
		seen[rc.code] = struct{}{}
		countryNamesZH[rc.code] = rc.nameZH
		entry := CountryEntry{
			Code:    rc.code,
			NameZH:  rc.nameZH,
			NameEN:  rc.nameEN,
			Flag:    CountryFlag(rc.code),
			Popular: rc.popular,
		}
		if rc.popular {
			popular = append(popular, entry)
		} else {
			others = append(others, entry)
		}
	}
	sort.Slice(others, func(i, j int) bool {
		return others[i].Code < others[j].Code
	})
	countryCatalog = make([]CountryEntry, 0, len(popular)+len(others))
	countryCatalog = append(countryCatalog, popular...)
	countryCatalog = append(countryCatalog, others...)
}

// CountryCatalog returns a copy of the ISO 3166-1 alpha-2 country list (popular regions first, then A-Z).
func CountryCatalog() []CountryEntry {
	out := make([]CountryEntry, len(countryCatalog))
	copy(out, countryCatalog)
	return out
}
