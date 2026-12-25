import { EditorView, keymap } from '@codemirror/view';
import { EditorState } from '@codemirror/state';
import { autocompletion, closeCompletion, completionKeymap, completionStatus, insertCompletionText, pickedCompletion, snippetCompletion, startCompletion } from '@codemirror/autocomplete';

const PROPERTY = /^(req|dns|smtp)\.[\w]*$/;
const WORD = /[\w.]*$/;
const SYMBOL = /[!<>=&|+*/%\-]+$/;
const ENDING_OPERATOR = /(?:==|!=|>=|<=|>|<|&&|\|\||\band\b|\bor\b|\bin\b|\bcontains\b|\bmatches\b|\bstartsWith\b|\bendsWith\b|\+|-|\*|\/|%|\bnot\b|!)\s*$/;
const TOKENS = /"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[A-Za-z_]\w*|\d+(?:\.\d+)?|==|!=|<=|>=|&&|\|\||[^\s]/g;
const FUNCTION_TYPES = {
  all: 'bool', any: 'bool', none: 'bool', one: 'bool', hasPrefix: 'bool', hasSuffix: 'bool',
  len: 'int', count: 'int', findIndex: 'int', findLastIndex: 'int', int: 'int', indexOf: 'int', lastIndexOf: 'int',
  float: 'float64', ceil: 'float64', floor: 'float64', round: 'float64',
  type: 'string', string: 'string', trim: 'string', trimPrefix: 'string', trimSuffix: 'string',
  upper: 'string', lower: 'string', replace: 'string', repeat: 'string', join: 'string',
  toJSON: 'string', toBase64: 'string', fromBase64: 'string', split: '[]string', splitAfter: '[]string'
};

function lastAtom(source) {
  const tokens = [...source.matchAll(TOKENS)];
  if (!tokens.length) return '';
  function startAt(index) {
    const token = tokens[index][0];
    if ([')', ']', '}'].includes(token)) {
      let depth = 1;
      let start = index;
      while (start > 0 && depth) {
        const previous = tokens[--start][0];
        if ([')', ']', '}'].includes(previous)) depth++;
        else if (['(', '[', '{'].includes(previous)) depth--;
      }
      if (depth) return index;
      // Calls and indexes are one operand, including nested calls/indexes.
      if (start > 0 && tokens[start - 1].index + tokens[start - 1][0].length === tokens[start].index
        && /^(?:[A-Za-z_]\w*|\)|\])$/.test(tokens[start - 1][0])) return startAt(start - 1);
      return start;
    }
    if (index > 1 && tokens[index - 1][0] === '.') return startAt(index - 2);
    return index;
  }
  const last = tokens[tokens.length - 1];
  return source.slice(tokens[startAt(tokens.length - 1)].index, last.index + last[0].length);
}

// Only inspect operators in the current expression, outside strings and completed
// calls/indexes. A comparison's result is boolean even when its last value isn't.
function expressionType(source, operands) {
  const frames = [false];
  const tokens = source.match(TOKENS) || [];
  for (const token of tokens) {
    if (['(', '[', '{'].includes(token)) {
      frames.push(false);
    } else if ([')', ']', '}'].includes(token) && frames.length > 1) {
      frames.pop();
    } else if ([',', '&&', '||', 'and', 'or'].includes(token)) {
      frames[frames.length - 1] = false;
    } else if (['==', '!=', '<', '<=', '>', '>=', 'in', 'contains', 'matches', 'startsWith', 'endsWith'].includes(token)) {
      frames[frames.length - 1] = true;
    }
  }
  return frames[frames.length - 1] ? 'bool' : typeOfAtom(lastAtom(source), operands);
}

function stringState(source) {
  let quote = '';
  let escaped = false;
  let start = -1;
  for (let i = 0; i < source.length; i++) {
    const char = source[i];
    if (escaped) {
      escaped = false;
    } else if (quote && char === '\\') {
      escaped = true;
    } else if (quote && char === quote) {
      quote = '';
      start = -1;
    } else if (!quote && (char === '"' || char === "'")) {
      quote = char;
      start = i;
    }
  }
  return { quote, start };
}

function stringEnd(source, string, fallback) {
  let escaped = false;
  for (let i = string.start + 1; i < source.length; i++) {
    if (escaped) escaped = false;
    else if (source[i] === '\\') escaped = true;
    else if (source[i] === string.quote) return i;
  }
  return fallback;
}

function getOperands(schema) {
  const operands = [];
  for (const variable of schema.variables || []) {
    operands.push({
      label: variable.name,
      type: variable.type,
      enum: variable.enum || [],
      kind: 'variable'
    });
  }
  for (const [scope, fields] of Object.entries(schema.fields || {})) {
    for (const field of fields) {
      operands.push({
        label: `${scope}.${field.name}`,
        type: field.type,
        enum: field.enum || [],
        kind: 'property'
      });
    }
  }
  return operands;
}

function typeOfAtom(atom, operands) {
  if (atom.startsWith('(') && atom.endsWith(')')) return expressionType(atom.slice(1, -1), operands);
  const base = atom.match(/^([\w.]+)/)?.[1];
  const known = operands.find((operand) => operand.label === (base || atom));
  if (known && base && atom.length > base.length) {
    let type = known.type;
    const indexes = atom.slice(base.length).match(/\[[^\]]+\]/g) || [];
    for (const _index of indexes) {
      if (type.startsWith('[]')) type = type.slice(2);
      else if (type.startsWith('map[')) type = type.slice(type.indexOf(']') + 1);
      else return '';
    }
    return type;
  }
  if (known) return known.type;
  if (/^(?:true|false)$/.test(atom)) return 'bool';
  if (/^\d+$/.test(atom)) return 'int';
  if (/^\d+\.\d+$/.test(atom)) return 'float64';
  if (/^(?:"|')/.test(atom)) return 'string';
  if (/\)$/.test(atom) && atom.includes('(')) {
    const name = atom.slice(0, atom.indexOf('('));
    return FUNCTION_TYPES[name] || '';
  }
  return '';
}

function enumForLeftSide(source, operands) {
  const match = source.match(/([\w.]+)\s*(?:==|!=)\s*$/)
    || source.match(/([\w.]+)\s+(?:not\s+)?in\s*\[(?:\s*(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*')\s*,)*\s*$/);
  if (!match) return [];
  return operands.find((operand) => operand.label === match[1])?.enum || [];
}

function makeOption(label, type, extra = {}) {
  return { label, type, ...extra };
}

function operatorCompletion(operator) {
  return makeOption(operator, 'keyword', {
    apply(view, completion, from, to) {
      const before = view.state.doc.sliceString(0, from);
      const after = view.state.doc.sliceString(to, to + 1);
      const text = `${before && !/\s$/.test(before) ? ' ' : ''}${operator}${after && /^\s/.test(after) ? '' : ' '}`;
      view.dispatch({ ...insertCompletionText(view.state, text, from, to), annotations: pickedCompletion.of(completion) });
    }
  });
}

function operatorOptions(type, operators) {
  const allowed = new Set();
  if (type === 'string') {
    ['==', '!='].forEach((op) => allowed.add(op));
    ['<', '<=', '>', '>=', 'contains', 'startsWith', 'endsWith', 'matches', '+'].forEach((op) => allowed.add(op));
    allowed.add('in');
  } else if (type === 'int' || type === 'float64') {
    ['==', '!='].forEach((op) => allowed.add(op));
    ['<', '<=', '>', '>=', '+', '-', '*', '/', '%', 'in'].forEach((op) => allowed.add(op));
  } else if (type === 'bool') {
    ['==', '!='].forEach((op) => allowed.add(op));
    ['&&', '||', 'and', 'or', 'in'].forEach((op) => allowed.add(op));
  }
  return operators.filter((operator) => allowed.has(operator)).map(operatorCompletion);
}

function valueOptions(schema, operands, expectedType = '') {
  const compatible = (operand) => {
    if (!expectedType || expectedType === 'any') return true;
    if (expectedType.startsWith('collection:')) {
      const itemType = expectedType.slice('collection:'.length);
      if (operand.type.startsWith('[]')) return operand.type.slice(2) === itemType;
      if (operand.type.startsWith('map[')) return operand.type.slice(4, operand.type.indexOf(']')) === itemType;
      return false;
    }
    return operand.type === expectedType;
  };
  const options = operands.filter(compatible).map((operand) => makeOption(operand.label, operand.kind, { detail: operand.type }));
  if (!expectedType || expectedType === 'bool') {
    options.push(makeOption('true', 'constant'), makeOption('false', 'constant'));
  }
  if (expectedType === 'string') options.push(snippetCompletion('"${}"', { label: '""', type: 'constant', detail: 'string' }));
  if (expectedType.startsWith('collection:')) options.push(snippetCompletion('[${}]', { label: '[]', type: 'constant', detail: 'array' }));
  for (const name of schema.functions || []) {
    const type = FUNCTION_TYPES[name];
    if (type && !compatible({ type })) continue;
    options.push(snippetCompletion(`${name}(\${})`, { label: `${name}()`, type: 'function', detail: type || '' }));
  }
  return options;
}

export function expressionCompletions(context, getSchema) {
  const result = findCompletions(context, getSchema);
  if (!result || (result.to ?? context.pos) <= context.pos) return result;
  // CodeMirror filters using the result range. Keep text after the cursor out
  // of that range, but replace it when accepting a completion.
  const extra = result.to - context.pos;
  return {
    ...result,
    to: context.pos,
    options: result.options.map((option) => ({
      ...option,
      apply(view, completion, from, to) {
        if (typeof option.apply === 'function') option.apply(view, completion, from, to + extra);
        else view.dispatch({
          ...insertCompletionText(view.state, option.apply ?? option.label, from, to + extra),
          annotations: pickedCompletion.of(completion)
        });
      }
    }))
  };
}

function findCompletions(context, getSchema) {
  // Recompute after each edit: dots, quotes, and operators change the context.
  // A broad validFor pattern would keep the previous context's options alive.
  const source = context.state.doc.sliceString(0, context.pos);
  if (!source.trim() && !context.explicit) return null;
  const schema = getSchema() || {};
  const operands = getOperands(schema);
  const symbol = context.matchBefore(SYMBOL);
  const completeSymbol = symbol && ENDING_OPERATOR.test(source)
    && (symbol.text !== '!' || !typeOfAtom(lastAtom(source.slice(0, symbol.from)), operands));
  const word = completeSymbol
    ? { from: context.pos, to: context.pos, text: '' }
    : symbol || context.matchBefore(WORD);
  const suffix = context.state.doc.sliceString(context.pos);
  const to = context.pos + (suffix.match(symbol && !completeSymbol ? /^[!<>=&|+*/%\-]*/ : /^[\w.]*/)?.[0].length || 0);
  const prefix = context.state.doc.sliceString(0, word?.from ?? context.pos);
  const token = word?.text || '';
  const properties = schema.fields || {};

  const string = stringState(source);
  if (string.quote) {
    const values = enumForLeftSide(source.slice(0, string.start), operands);
    if (!values.length) return null;
    const end = stringEnd(context.state.doc.toString(), string, context.pos);
    return {
      from: string.start + 1,
      to: end + (context.state.doc.sliceString(end, end + 1) === string.quote ? 1 : 0),
      options: values.map((value) => makeOption(value, 'constant', {
        apply: `${value}${string.quote}`
      }))
    };
  }

  const property = token.match(PROPERTY) || prefix.match(/(req|dns|smtp)\.$/);
  const completeProperty = operands.some((operand) => operand.label === token);
  if (property && (!completeProperty || !context.explicit)) {
    const scope = property[1];
    const scopeFields = properties[scope] || [];
    if (!scopeFields.length) return null;
    const from = word ? word.from : context.pos;
    return {
      from,
      to,
      options: scopeFields.map((field) => makeOption(`${scope}.${field.name}`, 'property', { detail: field.type }))
    };
  }

  const trimmedPrefix = prefix.trimEnd();
  const atomBeforeToken = lastAtom(trimmedPrefix);
  if (token.length > 0 && 'not'.startsWith(token) && atomBeforeToken && operands.some((operand) => operand.label === atomBeforeToken)) {
    const type = typeOfAtom(atomBeforeToken, operands);
    const negated = operatorOptions(type, schema.operators || [])
      .filter((option) => ['in', 'contains', 'matches', 'startsWith', 'endsWith'].includes(option.label))
      .map((option) => operatorCompletion(`not ${option.label}`));
    return { from: word.from, to, options: negated };
  }

  if (/\bnot\s*$/.test(trimmedPrefix)) {
    const beforeNot = trimmedPrefix.replace(/\bnot\s*$/, '').trimEnd();
    const left = lastAtom(beforeNot);
    if (left) {
      const options = operatorOptions(typeOfAtom(left, operands), schema.operators || [])
        .filter((option) => ['in', 'contains', 'matches', 'startsWith', 'endsWith'].includes(option.label));
      return { from: word?.from ?? context.pos, to, options };
    }
  }
  if (ENDING_OPERATOR.test(trimmedPrefix) || /[,(\[]\s*$/.test(trimmedPrefix)) {
    let expectedType = '';
    const operator = trimmedPrefix.match(/(==|!=|>=|<=|>|<|&&|\|\||\band\b|\bor\b|\bin\b|\bcontains\b|\bmatches\b|\bstartsWith\b|\bendsWith\b|\+|-|\*|\/|%)\s*$/)?.[1];
    let leftSource = trimmedPrefix.slice(0, trimmedPrefix.length - (operator || '').length).trimEnd();
    leftSource = leftSource.replace(/\bnot\s*$/, '').trimEnd();
    const left = lastAtom(leftSource);
    if (operator === 'in') {
      const leftType = left ? typeOfAtom(left, operands) : '';
      expectedType = leftType ? `collection:${leftType}` : 'collection:';
    }
    else if (operator && ['&&', '||', 'and', 'or'].includes(operator)) expectedType = 'bool';
    else if (!operator && /(?:!|\bnot)\s*$/.test(trimmedPrefix)) expectedType = 'bool';
    else if (left) expectedType = typeOfAtom(left, operands);
    const options = valueOptions(schema, operands, expectedType);
    if (operator === '==' || operator === '!=') {
      options.push(...enumForLeftSide(trimmedPrefix, operands).map((value) => makeOption(`"${value}"`, 'constant')));
    }
    return {
      from: word?.from ?? context.pos,
      to,
      options
    };
  }

  const completeToken = token && operands.some((operand) => operand.label === token);
  const previousAtom = lastAtom(trimmedPrefix);
  if (completeToken || previousAtom) {
    const type = expressionType(completeToken ? source : trimmedPrefix, operands);
    const operatorFrom = completeToken ? context.pos : (word?.from ?? context.pos);
    const options = operatorOptions(type, schema.operators || []);
    if (!options.length) return null;
    return { from: operatorFrom, to: completeToken ? context.pos : to, options };
  }

  const unary = (schema.operators || []).filter((operator) => operator === '!' || operator === 'not');
  return {
    from: word?.from ?? context.pos,
    to,
    options: [...valueOptions(schema, operands), ...unary.map(operatorCompletion)]
  };
}

export function refreshEditorSchema(editor) {
  if (!editor || completionStatus(editor.state) === null) return;
  closeCompletion(editor);
  startCompletion(editor);
}

export function createEditor(parent, getSchema, onChange, initialValue = '') {
  return new EditorView({
    state: EditorState.create({
      doc: initialValue,
      extensions: [EditorView.contentAttributes.of({ 'aria-label': 'Rule expression' }), EditorView.lineWrapping, autocompletion({ override: [(context) => expressionCompletions(context, getSchema)], activateOnCompletion: (completion) => completion.type === 'function' || completion.type === 'keyword' }), keymap.of(completionKeymap), EditorView.updateListener.of((update) => {
        if (update.docChanged) onChange(update.state.doc.toString());
      })]
    }),
    parent
  });
}
