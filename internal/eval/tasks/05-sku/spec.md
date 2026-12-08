Write `ValidSKU(s string) bool`.

A stock number has the form `LLL-DDDD-C`: three uppercase ASCII letters, a dash, four digits, a dash and one
uppercase check letter. Nothing else is allowed (no spaces, no lowercase, no other characters, exact length 10).

The check letter is computed from the other seven characters:

- Each of the three letters counts its alphabet value (A=1 ... Z=26) times its position: ×1, ×2, ×3.
- Each of the four digits counts its value times 4, 5, 6 and 7 (first to last).
- Add everything up to S. The check letter is the letter at position `S mod 26` counting from A=0, B=1, ..., Z=25.

Example: `ABC-1234-W`. Letters 1×1 + 2×2 + 3×3 = 14; digits 1×4 + 2×5 + 3×6 + 4×7 = 60; S = 74; 74 mod 26 = 22,
which is W. So `ABC-1234-W` is valid and `ABC-1234-V` is not.

Return true only for a correctly formed stock number with the right check letter.
