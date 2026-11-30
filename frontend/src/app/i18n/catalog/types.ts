// A message is a plain string, or — when it depends on a count — the plural
// forms the language needs. "other" is always required and is the fallback;
// {name} placeholders are filled from the params of t().
export type PluralForms = {
  zero?: string;
  one?: string;
  two?: string;
  few?: string;
  many?: string;
  other: string;
};
export type Message = string | PluralForms;
