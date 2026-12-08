Write `TopWords(text string, k int) []string`.

A word is a run of ASCII letters (a-z, A-Z); every other character separates words. Words are compared in lower
case and returned in lower case.

Return the `k` most frequent words, most frequent first. Words with the same count are ordered alphabetically.
If there are fewer than `k` different words, return all of them. `k` of 0 or less, or a text without words, gives an
empty result (nil or empty slice).
