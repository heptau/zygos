# WHO BMI-for-age reference (5-19 years)

`who_bmi_for_age.csv` (columns `sex,month,L,M,S`; `M` = boys, `F` = girls; months 61-228) holds the LMS parameters of the
WHO Growth Reference 5-19 years (de Onis M. et al., Bull World Health Organ 2007;85:660-667).

Source, expanded z-score tables, downloaded 2026-12-01 from the WHO page
https://www.who.int/tools/growth-reference-data-for-5to19-years/indicators/bmi-for-age :

- `bmi-boys-z-who-2007-exp.xlsx`
- `bmi-girls-z-who-2007-exp.xlsx`

Only the Month, L, M and S columns were taken over (numbers unchanged apart from dropping float noise); the SD columns of the
same files were used to verify the data (max difference 0.0005, the rounding of WHO's table). Check the WHO page for the terms
of use of the data.

## who_height_for_age.csv

Height-for-age, columns `sex,month,L,M,S`, months 0-228 (both sexes), L is 1 throughout. Joined from four WHO files, downloaded
2026-12-01:

- 0-60 months: WHO Child Growth Standards 2006, length/height-for-age expanded z-score tables
  (`lhfa-boys-zscore-expanded-tables.xlsx`, `lhfa-girls-zscore-expanded-tables.xlsx`, from
  https://www.who.int/tools/child-growth-standards/standards/length-height-for-age). The tables are by day; month *m* uses day
  round(*m* x 30.4375). Below 2 years WHO measures length lying down, from 2 years height standing, hence a small step at 24 months.
- 61-228 months: WHO Growth Reference 2007, `hfa-boys-z-who-2007-exp.xlsx` and `hfa-girls-z-who-2007-exp.xlsx`, from
  https://www.who.int/tools/growth-reference-data-for-5to19-years/indicators/height-for-age .

Verified like the BMI table: SD columns of the WHO files recomputed from L/M/S differ by at most 0.0005. Check the WHO pages for the
terms of use of the data.
