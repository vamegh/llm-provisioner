Write `ParseKV(s string) (map[string]string, error)`.

`s` is a list of settings separated by `;`. A setting is `key=value` or a bare `key`.

- Spaces and tabs around keys and around values are ignored. Pieces that are empty or only spaces are skipped.
- A bare key (no `=`) has the value `true`.
- A value may be quoted with `"` or `'`. The quotes are removed; inside quotes `;` and `=` are ordinary characters
  and spaces are kept. Inside quotes a backslash escapes the next character (`\"`, `\'`, `\\`). Outside quotes a
  backslash is an ordinary character. Nothing but spaces may follow the closing quote within the setting.
- Without quotes the value is the text up to the next `;` (it may contain `=`), with the outer spaces removed.
- Errors: an empty key (`=x`), a key that appears twice, a quote that is never closed, text after a closing quote.
  On an error the returned map is nil.
- An empty or blank `s` gives an empty, non-nil map.
