package bridge

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/atmega168/ShockBridge/internal/device"
	"github.com/atmega168/ShockBridge/internal/device/mock"
	"github.com/atmega168/ShockBridge/internal/engine"
)

// AddMocks adds n mock devices after the configured ones. They log each
// command and send nothing. They are not saved to the settings file.
func (b *Bridge) AddMocks(n int) {
	base := 0
	for _, d := range b.Eng.Devices() {
		base = max(base, d.Num)
	}
	for _, d := range b.Settings().Devices {
		base = max(base, d.Num)
	}
	for i := 1; i <= n; i++ {
		num := base + i
		b.names.Store(num, fmt.Sprintf("Mock %d", i))
		b.Eng.AddDevice(engine.DeviceConfig{
			Num: num, Name: fmt.Sprintf("Mock %d", i),
			Driver:     &loggingMock{Driver: mock.New(device.Caps{MinInterval: 50 * time.Millisecond, CanStop: true}), log: b.Log, num: num},
			Caps:       engine.Caps{Shock: 100, Vibrate: 100},
			DoseBudget: 100, CooldownRate: 1,
		})
	}
}

// Arm arms the given devices; nil arms every running device.
func (b *Bridge) Arm(nums []int) error {
	if nums == nil {
		for _, d := range b.Eng.Devices() {
			nums = append(nums, d.Num)
		}
	}
	for _, n := range nums {
		if r := b.Exec(fmt.Sprintf("DA D%d E1", n)); !strings.HasPrefix(r, "ok") {
			return fmt.Errorf("arm device %d: %s", n, r)
		}
	}
	return nil
}

type loggingMock struct {
	*mock.Driver
	log *slog.Logger
	num int
}

func (m *loggingMock) Send(ctx context.Context, op device.Op, value int, d time.Duration) error {
	m.log.Info("mock device", "device", m.num, "op", op.String(), "value", value, "ms", d.Milliseconds())
	return m.Driver.Send(ctx, op, value, d)
}
