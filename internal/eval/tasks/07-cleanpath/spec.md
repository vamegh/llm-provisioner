Write `Clean(p string) string`, a cleaner for slash-separated paths.

1. Replace runs of slashes with one slash.
2. Drop every `.` element.
3. Each `..` element removes the element before it. At the start of an absolute path (`/..`) it is dropped. At the start
   of a relative path, or after other `..` elements, it is kept (`../a`, `../../b`).
4. An absolute path stays absolute (`/` stays `/`).
5. If `p` ends with a slash and the result is not `/` and not empty, the result ends with one slash too.
6. A result with no elements is `/` for an absolute path and `.` for a relative path (also for an empty `p`). A
   relative result that is only `.` never gets a trailing slash.

Examples: `a//b/./c/` → `a/b/c/`, `/x/../../y` → `/y`, `a/../../b` → `../b`, `./` → `.`.
