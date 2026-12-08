Write `ParseRanges(s string) ([]int, error)`.

The input is a comma-separated list of items. An item is a number `N` or a range `A-B` (A and B included).
Spaces around items and around the `-` are allowed. Numbers are whole numbers from 0 to 10000.

Return every number the items name, sorted from small to large, each number once.

- An empty string, or a string of only spaces, gives an empty result and no error.
- Empty items (two commas in a row, or a comma at the start or end) are an error.
- A range whose start is bigger than its end (`7-3`) is an error.
- Anything that is not a number or a range (`a`, `1-`, `-3`, `1-2-3`, `5.5`), or a number above 10000, is an error.
- On an error the returned slice is nil.
