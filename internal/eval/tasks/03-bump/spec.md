Write `Bump(version, part string) (string, error)`.

`version` is `MAJOR.MINOR.PATCH` or `MAJOR.MINOR.PATCH-rc.N` (whole numbers without leading zeros, except 0 itself;
N is a whole number). `part` is `major`, `minor`, `patch` or `rc`. Return the next version:

| part  | release `1.2.3` | release candidate `1.2.3-rc.4` |
|-------|-----------------|--------------------------------|
| major | `2.0.0`         | `1.0.0-rc.4` becomes `1.0.0` when MINOR and PATCH are 0, else MAJOR+1: `2.0.0` |
| minor | `1.3.0`         | `1.2.0-rc.4` becomes `1.2.0` when PATCH is 0, else `1.3.0` |
| patch | `1.2.4`         | `1.2.3` (the candidate is released) |
| rc    | `1.2.4-rc.0`    | `1.2.3-rc.5` |

Anything else is an error (empty string, missing parts, letters, leading zeros like `01.2.3`, a negative number, a
suffix other than `-rc.N`, an unknown part). On an error the returned string is empty.
