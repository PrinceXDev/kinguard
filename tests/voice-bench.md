# Voice clone bench

Corpus: `lab-fixtures` (24 files). Inconclusive: 0.

If the corpus came from `kgctl voice-fixtures --bench`, these are formant-synthesised lab signals: the numbers prove the pipeline end to end, not real-world accuracy. Put real recordings and real clones under `real/` and `fake/` to measure that.

| | flagged | not flagged |
|---|---|---|
| fake | 12 | 0 |
| real | 0 | 12 |

Recall 1.00, false-positive rate 0.00.

| file | truth | verdict | score | flagged |
|---|---|---|---|---|
| human-01.wav | real | no_signs | 0.00 |  |
| human-02.wav | real | no_signs | 0.00 |  |
| human-03.wav | real | no_signs | 0.00 |  |
| human-04.wav | real | no_signs | 0.00 |  |
| human-05.wav | real | no_signs | 0.00 |  |
| human-06.wav | real | no_signs | 0.00 |  |
| human-07.wav | real | no_signs | 0.00 |  |
| human-08.wav | real | no_signs | 0.20 | rhythm |
| human-09.wav | real | no_signs | 0.00 |  |
| human-10.wav | real | no_signs | 0.00 |  |
| human-11.wav | real | no_signs | 0.00 |  |
| human-12.wav | real | no_signs | 0.00 |  |
| clone-01.wav | fake | likely_synthetic | 0.96 | background, seam, jitter, periodicity, intonation, rhythm |
| clone-02.wav | fake | likely_synthetic | 0.64 | jitter, breath, rhythm |
| clone-03.wav | fake | likely_synthetic | 0.96 | background, seam, jitter, periodicity, intonation, rhythm |
| clone-04.wav | fake | likely_synthetic | 0.71 | jitter, breath, rhythm |
| clone-05.wav | fake | likely_synthetic | 0.96 | background, seam, jitter, periodicity, intonation, rhythm |
| clone-06.wav | fake | likely_synthetic | 0.70 | jitter, intonation, breath, rhythm |
| clone-07.wav | fake | likely_synthetic | 0.96 | background, seam, jitter, periodicity, intonation, rhythm |
| clone-08.wav | fake | likely_synthetic | 0.60 | jitter, breath, rhythm |
| clone-09.wav | fake | likely_synthetic | 0.96 | background, seam, jitter, periodicity, intonation, rhythm |
| clone-10.wav | fake | likely_synthetic | 0.62 | jitter, breath, rhythm |
| clone-11.wav | fake | likely_synthetic | 0.96 | background, seam, jitter, periodicity, intonation, rhythm |
| clone-12.wav | fake | likely_synthetic | 0.66 | jitter, breath, rhythm |
