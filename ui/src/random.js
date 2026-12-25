const lower = 'abcdefghijklmnopqrstuvwxyz';
const upper = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ';
const digits = '0123456789';
const special = '!@#$%^&*()-_=+[]{};:,.?';
const zoneCharacters = lower + digits;
const passwordCharacters = lower + upper + digits + special;

function randomIndex(length) {
  const value = new Uint32Array(1);
  const limit = 0x100000000 - (0x100000000 % length);
  do {
    crypto.getRandomValues(value);
  } while (value[0] >= limit);
  return value[0] % length;
}

function randomCharacter(characters) {
  return characters[randomIndex(characters.length)];
}

export function generatePassword() {
  const characters = [randomCharacter(upper), randomCharacter(lower), randomCharacter(special)];
  while (characters.length < 20) characters.push(randomCharacter(passwordCharacters));
  for (let index = characters.length - 1; index > 0; index--) {
    const swap = randomIndex(index + 1);
    [characters[index], characters[swap]] = [characters[swap], characters[index]];
  }
  return characters.join('');
}

export function generateZoneName(length) {
  if (!Number.isInteger(length) || length < 1 || length > 63) {
    throw new RangeError('Zone name length must be between 1 and 63.');
  }
  let name = '';
  for (let index = 0; index < length; index++) name += randomCharacter(zoneCharacters);
  return name;
}
