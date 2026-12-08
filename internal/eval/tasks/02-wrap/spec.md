Write `Wrap(text string, width int) []string`.

Split `text` into words (runs of characters that are not whitespace; any Unicode whitespace separates words) and
fill lines greedily: a line holds as many words as fit, separated by one space, so that no line is longer than
`width` characters (count runes, not bytes). Return the lines in order.

- A word longer than `width` is cut into pieces of exactly `width` runes (the last piece may be shorter); each piece
  is placed like a word of its own, so the first piece starts a new line unless the current line is empty.
- No line has leading or trailing spaces. Empty lines are never produced.
- `width` below 1, or a text with no words, gives an empty result (nil or empty slice).
