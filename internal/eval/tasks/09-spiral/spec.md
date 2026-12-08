Write `Spiral(rows, cols int) [][]int`.

Return a grid with `rows` rows and `cols` columns filled with 1, 2, 3, ... in a clockwise spiral: start at the top
left cell, go right along the top row, then down the right column, left along the bottom row, up the left column,
and continue inwards the same way until every cell is filled.

`rows` or `cols` of 0 or less gives an empty result (nil or empty slice).

Example `Spiral(3, 4)`:

    1  2  3  4
    10 11 12 5
    9  8  7  6
