Write `Allow(times []int, limit, window int) []bool`.

`times` are the arrival times (whole seconds, not decreasing) of requests. Decide for each request, in order,
whether a sliding-window rate limiter lets it through:

- A request at time `t` is allowed when fewer than `limit` earlier **allowed** requests have times in the window
  `(t - window, t]` (later than `t - window`, up to and including `t`).
- Rejected requests do not count for later decisions.

Return one bool per request (true = allowed), in the same order. `limit` of 0 or less rejects every request.
`window` of 0 or less allows every request when `limit` is at least 1 (no window means no history counts).
An empty `times` gives an empty result (nil or empty slice).
