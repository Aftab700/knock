import { browserTimeZone, browserUTCOffset, catalogTimeZonePeriod, formatUTCOffset, timeZoneCatalogYear } from './timeZones.js';

export const defaultTimeZone = 'UTC';

const formatters = new Map();

function forTimeZone(timeZone, date) {
  const zone = timeZone || defaultTimeZone;
  if (!formatters.has(zone)) {
    const browserZone = browserTimeZone(zone);
    formatters.set(zone, browserZone ? {
      timestamp: new Intl.DateTimeFormat(undefined, {
        year: 'numeric', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', second: '2-digit', timeZone: browserZone,
      }),
      longName: new Intl.DateTimeFormat('en-US', { timeZone: browserZone, timeZoneName: 'long' }),
      offset: new Intl.DateTimeFormat('en-US', { timeZone: browserZone, timeZoneName: 'longOffset' }),
    } : null);
  }
  const cached = formatters.get(zone);
  const period = catalogTimeZonePeriod(zone, date);
  // Keep timestamps and picker labels consistent even with outdated Intl data.
  if (!cached || (period && date.getUTCFullYear() === timeZoneCatalogYear && browserUTCOffset(cached.offset, date) !== period.offset)) {
    if (!period) throw new RangeError(`Unsupported time zone: ${zone}`);
    const utc = forTimeZone(defaultTimeZone, date);
    return {
      timestamp: { format: (instant) => utc.timestamp.format(new Date(instant.getTime() + period.offset * 1000)) },
      longName: { formatToParts: () => [{ type: 'timeZoneName', value: `${zone} (${formatUTCOffset(period.offset)})` }] },
    };
  }
  return cached;
}

export function formatTimeZoneLabel(value, abbreviation = '', timeZone = defaultTimeZone) {
  const date = new Date(value);
  const longName = forTimeZone(timeZone, date).longName.formatToParts(date).find((part) => part.type === 'timeZoneName')?.value || timeZone;
  return abbreviation ? `${longName} (${abbreviation})` : longName;
}

export function formatTimestamp(value, abbreviation = '', timeZone = defaultTimeZone) {
  const date = new Date(value);
  const formatted = forTimeZone(timeZone, date).timestamp.format(date);
  return abbreviation ? `${formatted} ${abbreviation}` : formatted;
}
