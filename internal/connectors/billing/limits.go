package billing

import (
	"errors"
	"fmt"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Limits of a fetch of a billing connection (section 5.12.3, "Limits").
const (
	ReadLimit = 60 * time.Minute
	// MaxBytes is the size of the data files of one fetch of AWS or Azure: 10 GB.
	MaxBytes int64 = 10_000_000_000
	// MaxRows is the number of rows of one BigQuery fetch.
	MaxRows int64 = 20_000_000
)

// NoteContinues is the note of a fetch that a limit stopped before a month.
const NoteContinues = "The fetch continues at the next run."

// Errors of Limit.Take.
var (
	// ErrStop means that the month passes the limit and an earlier month fits. The fetch imports the earlier months
	// and gives NoteContinues.
	ErrStop = errors.New("the month passes a limit of the fetch")
	// ErrFirstMonth means that the first month alone passes the limit. The fetch fails with the fix of the connector.
	ErrFirstMonth = errors.New("the first month alone passes a limit of the fetch")
)

// Limit counts the bytes or the rows of the months that one fetch reads (section 5.12.3, "Months and limits").
type Limit struct {
	Max    int64
	used   int64
	months int
}

// Take adds the size of the next month. It returns ErrStop or ErrFirstMonth when the month does not fit.
func (l *Limit) Take(n int64) error {
	if l.used+n > l.Max {
		if l.months == 0 {
			return ErrFirstMonth
		}
		return ErrStop
	}
	l.used += n
	l.months++
	return nil
}

// TimeLimitError is the error of a fetch whose first month took longer than ReadLimit.
func TimeLimitError() *domain.Error {
	return domain.Errorf(domain.KindUpstream, "Fetch again when the network is faster.", "One month took more than 60 minutes.")
}

// SizeError is the error of an AWS or Azure month above MaxBytes.
func SizeError() *domain.Error {
	return domain.Errorf(domain.KindTooLarge, "Use the Parquet format for the export. If the problem stays, report it.",
		"One month of the export has more than 10 GB.")
}

// RowsError is the error of a BigQuery month above MaxRows.
func RowsError() *domain.Error {
	return domain.Errorf(domain.KindTooLarge, "Report this problem. The tool reads at most 20,000,000 rows in one fetch.",
		"One month has more than 20,000,000 rows.")
}

// CheckFreeSpace fails when the disk of dir has less than two times size bytes free: one for the download of a month
// and one for the archive copy (section 5.12.3).
func CheckFreeSpace(dir string, size int64, month time.Time) error {
	free, err := freeBytes(dir)
	if err != nil {
		return fmt.Errorf("examine the free space on the disk: %w", err)
	}
	need := 2 * size
	if free >= uint64(need) {
		return nil
	}
	return domain.Errorf(domain.KindTooLarge, "Make space on the disk, then fetch again.",
		"The disk does not have %s of free space for %s.", gigabytes(need), MonthName(month))
}

// gigabytes is a size in GB with one decimal, rounded up, for example "4.2 GB".
func gigabytes(n int64) string {
	tenths := (n + 99_999_999) / 100_000_000
	return fmt.Sprintf("%d.%d GB", tenths/10, tenths%10)
}
