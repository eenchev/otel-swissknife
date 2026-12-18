// A small line-based syntax highlighter for the code editors: JSON (the
// Composer), YAML (Collector configs, sampling policies) and OTTL (the
// Transforms steps). In OTTL, paths such as span.attributes are keys and
// enums such as SEVERITY_NUMBER_INFO are numbers. Each rule is a sticky
// regular expression; the first rule that matches at a position gives the
// class of the token.

export type Lang = "json" | "yaml" | "ottl";

export type TokenKind = "key" | "str" | "num" | "kw" | "fn" | "com" | "op" | "var";

export interface Token {
  text: string;
  kind?: TokenKind;
}

type Rule = [RegExp, TokenKind | undefined];

const STR_DQ = /"(?:[^"\\]|\\.)*"?/y;
const STR_SQ = /'(?:[^'\\]|\\.)*'?/y;
const NUM = /-?\b\d+(?:\.\d+)?(?:[eE][+-]?\d+)?\b/y;
const SPACE = /\s+/y;

const JSON_RULES: Rule[] = [
  [SPACE, undefined],
  [/"(?:[^"\\]|\\.)*"(?=\s*:)/y, "key"],
  [STR_DQ, "str"],
  [NUM, "num"],
  [/\b(?:true|false|null)\b/y, "kw"],
  [/\{\{[^}]*\}\}/y, "var"],
  [/[{}[\],:]/y, "op"],
];

const YAML_RULES: Rule[] = [
  [SPACE, undefined],
  [/#.*/y, "com"],
  [/\$\{[^}]*\}/y, "var"],
  [/(?!-\s)(?:"(?:[^"\\]|\\.)*"|'[^']*'|[^\s#:"'{}[\],][^#:{}[\],]*?)(?=:(?:\s|$))/y, "key"],
  [STR_DQ, "str"],
  [STR_SQ, "str"],
  [/(?:true|false|null|yes|no|on|off|~)(?=\s*(?:$|#|,|\]|\}))/y, "kw"],
  [/-?\d+(?:\.\d+)?(?:[a-zA-Z]+)?(?=\s*(?:$|#|,|\]|\}))/y, "num"],
  [/[-:{}[\],|>&*!]/y, "op"],
  [/[^\s#{}[\],][^#{}[\],]*?(?=\s+#|\s*[,\]}]|\s*$)/y, "str"],
];

const OTTL_RULES: Rule[] = [
  [SPACE, undefined],
  [/#.*/y, "com"],
  [STR_DQ, "str"],
  [NUM, "num"],
  [/\b(?:where|and|or|not|true|false|nil)\b/y, "kw"],
  [/[A-Za-z_][\w]*(?=\s*\()/y, "fn"],
  [/\b[A-Z][A-Z0-9]*_[A-Z0-9_]*\b/y, "num"],
  [/[A-Za-z_][\w]*(?:\.[A-Za-z_][\w]*)*/y, "key"],
  [/==|!=|>=|<=|[<>+\-*/=]/y, "op"],
];

const RULES: Record<Lang, Rule[]> = { json: JSON_RULES, yaml: YAML_RULES, ottl: OTTL_RULES };

// plain matches text that no rule takes: a word, or one other character.
const PLAIN = /[\w.$@]+|./y;

function matchAt(re: RegExp, line: string, at: number): string | null {
  re.lastIndex = at;
  const m = re.exec(line);
  return m && m[0] !== "" ? m[0] : null;
}

// tokenize splits one line into tokens. Text without a kind is plain.
export function tokenize(lang: Lang, line: string): Token[] {
  const out: Token[] = [];
  const push = (text: string, kind?: TokenKind): void => {
    const last = out[out.length - 1];
    if (last && last.kind === kind) {
      last.text += text;
    } else {
      out.push(kind ? { text, kind } : { text });
    }
  };
  let at = 0;
  while (at < line.length) {
    let hit = false;
    for (const [re, kind] of RULES[lang]) {
      const m = matchAt(re, line, at);
      if (m !== null) {
        push(m, kind);
        at += m.length;
        hit = true;
        break;
      }
    }
    if (!hit) {
      const m = matchAt(PLAIN, line, at) ?? line.charAt(at);
      push(m);
      at += m.length;
    }
  }
  return out;
}
