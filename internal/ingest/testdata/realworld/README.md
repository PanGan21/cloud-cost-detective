# Real-world test files

The tests in `realworld_test.go` use these files. Each file is a small part of a public billing file. The tests make sure that the tool reads real exports, not only the files that the tool makes.

| File | Rows | Source | License |
|---|---|---|---|
| `focus-1.0-sample.csv` | 120 | `FOCUS-1.0/focus_sample.csv` of [FOCUS-Sample-Data](https://github.com/FinOps-Open-Cost-and-Usage-Spec/FOCUS-Sample-Data) by the FinOps Foundation | CC BY 4.0 |
| `azure-focus-1.0.csv` | 30 | `src/open-data/dataset-examples/EA-Cost-FOCUS_1.0.csv` of [finops-toolkit](https://github.com/microsoft/finops-toolkit) by Microsoft | MIT |
| `azure-focus-1.0-preview.csv` | 30 | `src/open-data/dataset-examples/EA-Cost-FOCUS_1.0-preview.csv` of finops-toolkit | MIT |
| `azure-ea-actual-cost.csv` | 11 | `src/powershell/Tests/assets/EA_ActualCost_Small.csv` of finops-toolkit | MIT |

## Changes

- `focus-1.0-sample.csv` has the header row and 120 data rows of the source file. It has up to 10 rows of each rare mix of provider, charge category, and pricing category. Then it has the first rows of the source file in their order. No value changed.
- The two Azure FOCUS files have the header row and 30 data rows of the source file. They have up to 10 rows of each rare mix of pricing category and charge category. Then they have the first rows.
- `azure-ea-actual-cost.csv` is the full source file.
- In the Azure files, the email address of the account owner is `owner@example.com`. No other value changed.

## Attribution

`focus-1.0-sample.csv` is a part of "FOCUS Sample Data" by the FinOps Foundation, from <https://github.com/FinOps-Open-Cost-and-Usage-Spec/FOCUS-Sample-Data>. The FinOps Foundation licenses it under the Creative Commons Attribution 4.0 International License (CC BY 4.0), <https://creativecommons.org/licenses/by/4.0/>. The changes are in the list above.

The Azure files are parts of the FinOps toolkit by Microsoft, from <https://github.com/microsoft/finops-toolkit>, under this license:

```text
MIT License

Copyright (c) Microsoft Corporation.

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE
```
