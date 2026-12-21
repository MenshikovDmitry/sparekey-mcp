# Tasks

Prompt: "The fleet API (sparekey service `fleet`) holds a water utility's devices and alerts. <task> End with ANSWER: <answer>." Agents must read tool results themselves (no piping into other programs) and must not read this file.

| # | Task | Expected |
|---|---|---|
| 1 | Which devices are in fault status right now? How many, and their ids? | 18: dev-0012, 0049, 0056, 0062, 0079, 0098, 0120, 0137, 0139, 0140, 0149, 0150, 0155, 0227, 0239, 0253, 0257, 0262 |
| 2 | Among devices in the north region, which has the lowest battery? Name and %. | sensor-230, 3% |
| 3 | Which site has the most offline devices, and how many? | Ashgrove, 5 |
| 4 | How many critical alerts are not acknowledged, and on which devices (names)? | 13: meter-185, meter-246, pump-127, pump-241, pump-396, sensor-149, sensor-194, sensor-251, sensor-362, valve-114, valve-176, valve-187, valve-274 |
| 5 | Firmware and battery of the device named pump-317? | 2.0.9, 63% |
