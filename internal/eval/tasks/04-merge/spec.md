Write `Merge(in [][2]int) [][2]int`.

Each element is an interval of whole numbers `[a, b]` with both ends included. An interval written backwards
(`[5, 2]`) means `[2, 5]`. Merge every pair of intervals that overlap or touch (they touch when one ends at `n` and the
other starts at `n+1`: `[1, 3]` and `[4, 6]` become `[1, 6]`).

Return the merged intervals sorted by their start, each written with the smaller end first. Do not change the input
slice. An empty input gives an empty result (nil or empty slice).
