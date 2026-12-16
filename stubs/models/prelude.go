// DateTime is a `datetime` cast or a timestamp. It scans what the database holds (wall clock in app.timezone)
// and marshals as Eloquent does.
type DateTime struct{ time.Time }

// Date is a `date` cast: midnight in app.timezone.
type Date struct{ time.Time }

// DateTimeString and DateString are columns without a cast, which Eloquent prints as stored.
type (
	DateTimeString string
	DateString     string
)

// JSON is an `array` / `json` / `object` cast.
type JSON []byte

var appLocation = func() *time.Location {
	l, err := time.LoadLocation(appTimezone)
	if err != nil {
		panic(err)
	}
	return l
}()

func instant(v any) (time.Time, error) {
	var s string
	switch x := v.(type) {
	case time.Time:
		// drivers read a zoneless column as UTC: it is really app.timezone wall clock
		if _, offset := x.Zone(); offset != 0 {
			return x, nil
		}
		return time.Date(x.Year(), x.Month(), x.Day(), x.Hour(), x.Minute(), x.Second(), x.Nanosecond(), appLocation), nil
	case string:
		s = x
	case []byte:
		s = string(x)
	default:
		return time.Time{}, fmt.Errorf("cannot scan %T as a time", v)
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07", "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, appLocation); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("cannot parse time %q", s)
}

const eloquentTime = "2006-01-02T15:04:05.000000Z"

func (t *DateTime) Scan(v any) (err error) {
	t.Time, err = instant(v)
	return err
}

func (t DateTime) Value() (driver.Value, error) {
	return t.In(appLocation).Format("2006-01-02 15:04:05"), nil
}

func (t DateTime) MarshalJSON() ([]byte, error) {
	return []byte(`"` + t.UTC().Format(eloquentTime) + `"`), nil
}

func (d *Date) Scan(v any) error {
	t, err := instant(v)
	if err != nil {
		return err
	}
	y, m, day := t.In(appLocation).Date()
	d.Time = time.Date(y, m, day, 0, 0, 0, 0, appLocation)
	return nil
}

func (d Date) Value() (driver.Value, error) { return d.In(appLocation).Format("2006-01-02"), nil }

func (d Date) MarshalJSON() ([]byte, error) {
	return []byte(`"` + d.UTC().Format(eloquentTime) + `"`), nil
}

func stored(v any, layout string) (string, error) {
	switch x := v.(type) {
	case time.Time:
		return x.Format(layout), nil
	case string:
		return x, nil
	case []byte:
		return string(x), nil
	}
	return "", fmt.Errorf("cannot scan %T as a string", v)
}

func (s *DateTimeString) Scan(v any) error {
	x, err := stored(v, "2006-01-02 15:04:05")
	*s = DateTimeString(x)
	return err
}

func (s *DateString) Scan(v any) error {
	x, err := stored(v, "2006-01-02")
	*s = DateString(x)
	return err
}

func (j *JSON) Scan(v any) error {
	switch x := v.(type) {
	case nil:
		*j = nil
	case string:
		*j = JSON(x)
	case []byte:
		*j = append(JSON(nil), x...)
	default:
		return fmt.Errorf("cannot scan %T as JSON", v)
	}
	return nil
}

func (j JSON) Value() (driver.Value, error) {
	if j == nil {
		return nil, nil
	}
	return string(j), nil
}

func (j JSON) MarshalJSON() ([]byte, error) {
	if len(j) == 0 {
		return []byte("null"), nil
	}
	return j, nil
}

func (j *JSON) UnmarshalJSON(b []byte) error {
	*j = append(JSON(nil), b...)
	return nil
}

func decimal(v any, places int) (string, error) {
	switch x := v.(type) {
	case float64:
		return strconv.FormatFloat(x, 'f', places, 64), nil
	case int64:
		return strconv.FormatFloat(float64(x), 'f', places, 64), nil
	case string:
		return x, nil
	case []byte:
		return string(x), nil
	}
	return "", fmt.Errorf("cannot scan %T as a decimal", v)
}
