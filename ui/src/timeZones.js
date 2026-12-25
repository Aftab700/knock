import catalog from './timeZones.json' with { type: 'json' };

export const timeZoneCatalogYear = catalog.year;

function normalizeSearch(value) {
  return value.replaceAll('_', ' ').trim().toLowerCase()
    .replace(/\b(?:gmt|utc)([+-])0?(\d{1,2}):(\d{2})\b/g, (_, sign, hours, minutes) => `utc${sign}${hours.padStart(2, '0')}:${minutes}`);
}

export function canonicalTimeZone(value, zones = catalog.zones) {
  return zones.find((zone) => zone.value === value || zone.aliases.includes(value))?.value || value;
}

export function browserTimeZone(value) {
  const zone = catalog.zones.find((zone) => zone.value === value || zone.aliases.includes(value));
  for (const candidate of [value, ...(zone ? [zone.value, ...zone.aliases] : [])]) {
    try {
      new Intl.DateTimeFormat('en-US', { timeZone: candidate });
      return candidate;
    } catch (error) {
      if (!(error instanceof RangeError)) throw error;
    }
  }
  return '';
}

export function catalogTimeZonePeriod(value, instant) {
  const zone = catalog.zones.find((zone) => zone.value === value || zone.aliases.includes(value));
  return zone ? currentPeriod(zone.periods, instant) : undefined;
}

export function formatUTCOffset(seconds) {
  const minutes = Math.round(Math.abs(seconds) / 60);
  return `UTC${seconds < 0 ? '-' : '+'}${String(Math.floor(minutes / 60)).padStart(2, '0')}:${String(minutes % 60).padStart(2, '0')}`;
}

function currentPeriod(periods, instant, formatter) {
  const timestamp = instant.getTime() / 1000;
  let period = periods.findLast((period) => period.start <= timestamp) || periods[0];
  // Use the browser's current offset as well, so labels still follow DST if
  // the catalog was generated in a previous year.
  if (formatter && instant.getUTCFullYear() !== catalog.year) {
    const offset = browserUTCOffset(formatter, instant);
    if (offset !== undefined && period?.offset !== offset) {
      period = periods.find((candidate) => candidate.offset === offset) || { offset, abbreviation: formatUTCOffset(offset) };
    }
  }
  return period;
}

export function browserUTCOffset(formatter, instant) {
  const name = formatter.formatToParts(instant).find((part) => part.type === 'timeZoneName')?.value;
  const match = name?.match(/^GMT(?:([+-])(\d{2}):(\d{2})(?::(\d{2}))?)?$/);
  if (!match) return undefined;
  return match[1] ? (match[1] === '-' ? -1 : 1) * (+match[2] * 3600 + +match[3] * 60 + +(match[4] || 0)) : 0;
}

export function timeZoneOptions(currentZone = '', zones = catalog.zones, instant = new Date()) {
  const entries = new Map(zones.map((zone) => [zone.value, zone]));
  currentZone = canonicalTimeZone(currentZone, zones);
  if (currentZone && !entries.has(currentZone)) entries.set(currentZone, { value: currentZone, aliases: [], periods: [] });
  const year = catalog.year;
  // Index both seasons so abbreviations remain searchable throughout the year.
  const dates = [new Date(Date.UTC(year, 0, 1)), new Date(Date.UTC(year, 6, 1)), instant];
  return [...entries.values()].map(({ value, aliases, periods }) => {
    const abbreviations = new Set(periods.map((period) => normalizeSearch(period.abbreviation)));
    const names = [value, ...periods.flatMap((period) => [period.abbreviation, formatUTCOffset(period.offset)])];
    let offsetFormatter;
    let browserZone;
    // A browser may recognize an older alias before it recognizes the current name.
    for (const candidate of [value, ...aliases]) {
      try {
        offsetFormatter = new Intl.DateTimeFormat('en-US', { timeZone: candidate, timeZoneName: 'longOffset' });
        browserZone = candidate;
        break;
      } catch (error) {
        if (!(error instanceof RangeError)) throw error;
      }
    }
    const period = currentPeriod(periods, instant, offsetFormatter);
    if (period) abbreviations.add(normalizeSearch(period.abbreviation));
    const label = period ? `(${formatUTCOffset(period.offset)}) ${value} (${period.abbreviation})` : value;
    try {
      if (browserZone) {
        for (const style of ['short', 'long', 'longGeneric']) {
          const formatter = new Intl.DateTimeFormat('en-US', { timeZone: browserZone, timeZoneName: style });
          for (const date of dates) {
            const name = formatter.formatToParts(date).find((part) => part.type === 'timeZoneName')?.value || '';
            names.push(name);
            if (style === 'short' && /^[A-Za-z]{2,6}$/.test(name)) abbreviations.add(normalizeSearch(name));
          }
        }
      }
    } catch (error) {
      // Older browsers may not recognize newer IANA names. They remain
      // selectable and searchable by identifier and catalog abbreviations.
      if (!(error instanceof RangeError)) throw error;
    }
    return { value, label, offset: period?.offset || 0, abbreviations: [...abbreviations], searchText: normalizeSearch([label, ...names].join('\n')) };
  }).sort((a, b) => a.offset - b.offset || a.value.localeCompare(b.value));
}

export function filterTimeZones(options, query) {
  const terms = normalizeSearch(query).split(/\s+/).filter(Boolean);
  const abbreviations = new Set(options.flatMap((option) => option.abbreviations || []).filter((name) => /^[a-z]{2,6}$/.test(name)));
  return options.filter((option) => terms.every((term) => abbreviations.has(term)
    ? option.abbreviations?.includes(term)
    : option.searchText.includes(term)));
}
