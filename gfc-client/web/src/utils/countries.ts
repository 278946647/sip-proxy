// ISO 3166-1 alpha-2 country helpers for the unified object library.
// Names come from Intl.DisplayNames (zh-CN) so no static name table is needed.

const ISO_CODES =
  'AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN ' +
  'BO BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ ' +
  'DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL ' +
  'GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM ' +
  'JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME ' +
  'MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP ' +
  'NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD ' +
  'SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO ' +
  'TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS XK YE YT ZA ZM ZW'

export interface CountryOption {
  code: string
  name: string
  flag: string
}

function flagEmoji(code: string): string {
  const upper = code.toUpperCase()
  if (!/^[A-Z]{2}$/.test(upper)) return ''
  return String.fromCodePoint(...[...upper].map((c) => 127397 + c.charCodeAt(0)))
}

let displayNames: Intl.DisplayNames | null = null

function regionName(code: string): string {
  if (!displayNames) {
    try {
      displayNames = new Intl.DisplayNames(['zh-CN'], { type: 'region' })
    } catch {
      displayNames = null
    }
  }
  try {
    return displayNames?.of(code.toUpperCase()) ?? code.toUpperCase()
  } catch {
    return code.toUpperCase()
  }
}

let cached: CountryOption[] | null = null

/** All ISO countries sorted by Chinese name. */
export function countryOptions(): CountryOption[] {
  if (cached) return cached
  cached = ISO_CODES.split(' ')
    .filter(Boolean)
    .map((code) => ({ code: code.toLowerCase(), name: regionName(code), flag: flagEmoji(code) }))
    .sort((a, b) => a.name.localeCompare(b.name, 'zh-Hans-CN'))
  return cached
}

export function countryLabel(code: string): string {
  const c = code.trim().toLowerCase()
  if (!c) return ''
  return `${flagEmoji(c)} ${regionName(c)} (${c.toUpperCase()})`
}
