## Held-out set: 734 cases from 152 kinds (Argo CD v3.6.2 fixtures)

| method | agrees with the hand-written check | missed failures (Degraded judged Healthy or no health) | hidden waits (Progressing judged Healthy or no health) | false alarms (Healthy judged Degraded or Progressing) |
|---|---:|---:|---:|---:|
| none | 0 / 734 (0.0%) | 218 | 240 | 0 |
| kstatus | 124 / 734 (16.9%) | 192 | 219 | 3 |
| generic | 425 / 734 (57.9%) | 87 | 57 | 27 |

### none: expected (rows) vs judged (columns)

| expected | (no health) |
|---|---:|
| Degraded | 218 |
| Healthy | 217 |
| Missing | 3 |
| Progressing | 240 |
| Suspended | 36 |
| Unknown | 20 |

### kstatus: expected (rows) vs judged (columns)

| expected | (no health) | Healthy | Progressing |
|---|---:|---:|---:|
| Degraded | 96 | 96 | 26 |
| Healthy | 111 | 103 | 3 |
| Missing | 3 | 0 | 0 |
| Progressing | 126 | 93 | 21 |
| Suspended | 14 | 18 | 4 |
| Unknown | 10 | 10 | 0 |

### generic: expected (rows) vs judged (columns)

| expected | (no health) | Degraded | Healthy | Progressing | Suspended |
|---|---:|---:|---:|---:|---:|
| Degraded | 64 | 113 | 23 | 18 | 0 |
| Healthy | 59 | 2 | 130 | 25 | 1 |
| Missing | 3 | 0 | 0 | 0 | 0 |
| Progressing | 26 | 7 | 31 | 176 | 0 |
| Suspended | 19 | 0 | 3 | 8 | 6 |
| Unknown | 9 | 1 | 0 | 9 | 1 |
