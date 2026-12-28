# RAID Simulator

A RAID (Redundant Array of Independent Disks) simulator written in Go. It shows how RAID 0, 1, 10, 5 and 6 lay out data, and what each level can still read and write after disks fail.

Everything runs in memory: a "disk" is a list of byte chunks. It is a learning project, not a storage driver, and it does not touch real disks.

## 1. Project Scope

| Level | Layout | Minimum disks | Tolerated failures |
| --- | --- | --- | --- |
| RAID 0 | Striping | 1 | None |
| RAID 1 | Mirroring | 2 | All but one disk |
| RAID 10 | Striping over mirror pairs | 4 (even number) | One disk per pair |
| RAID 5 | Striping with one rotating parity chunk | 3 | Any 1 disk |
| RAID 6 | Striping with two parity chunks on fixed disks | 4 | Any 2 disks |

- **Write** at any byte offset and length. RAID 5 and RAID 6 split the data at stripe boundaries and use read-modify-write (RMW) for partly covered stripes.
- **Read** any byte range. Missing chunks come from the mirror or are reconstructed from parity.
- **Fail a disk** with `ClearDisk`. A failed disk stays failed. Writes skip it and keep its data recoverable through the mirror or parity.
- **Refuse writes** once more disks have failed than the level tolerates, so lost data never looks valid again.

### RAID 5 parity

The parity chunk is the XOR of the data chunks, implemented directly in [`raid5.go`](internal/raid/raid5.go):

```
P  = D0 ^ D1 ^ D2
D1 = D0 ^ D2 ^ P     (disk holding D1 failed)
```

The parity of stripe `s` is on disk `s % diskCount`, so parity writes are spread over all disks. With 3 disks:

| | Disk 0 | Disk 1 | Disk 2 |
| --- | --- | --- | --- |
| Stripe 0 | **P** | D0 | D1 |
| Stripe 1 | D2 | **P** | D3 |
| Stripe 2 | D4 | D5 | **P** |

RAID 6 has to survive two failures, which a single XOR cannot do. It uses Reed-Solomon coding from `github.com/klauspost/reedsolomon`.

## 2. How to Use

You need Go 1.27.4 or later. Run the commands from the repository root, because the program also writes its log to `log/log_output.txt`.

```
go build -o raid_simulator ./cmd
./raid_simulator raid --type <RAID_TYPE> --data <INPUT_DATA>
```

- `--type`: `raid0`, `raid1`, `raid10`, `raid5` or `raid6`
- `--data`: the string to write into the array

Each run writes the string, reads it back, fails one disk (two for RAID 6), and reads it again. For example:

```
./raid_simulator raid --type raid5 --data "RAID5WithParityProtection"
./raid_simulator raid --type raid6 --data "RAID6DoubleFaultTolerant"
```

RAID 0 has no redundancy, so its second read fails when the lost disk held part of the string.

Print the version:

```
./raid_simulator version
```

### Makefile Targets

| Target | Description |
| --- | --- |
| `make all` | Builds for Windows, macOS and Linux on amd64 and arm64, into `bin/` |
| `make build-<OS>-<ARCH>` | Builds one platform, for example `make build-linux-amd64` |
| `make test` | Runs all tests with the race detector |
| `make clean` | Deletes `bin/` |

Add `VERSION=<version>` to a build target to set the version that the binary reports.

## 3. Tests

```
go test ./...
```

- **Random operations:** every level runs random writes, reads and tolerable disk failures, and each read is compared with a plain byte slice.
- **Degraded writes:** each tolerable combination of failed disks is tested in small RAID 1, 10, 5 and 6 arrays.
- **RAID 5 parity:** exact parity bytes and their rotation.

## 4. Limitations and Next Steps

- A failed disk cannot be replaced or rebuilt yet.
- RAID 6 parity does not rotate, so the last two disks take every parity write.
- Controllers are not safe for concurrent use.
- Only whole-disk failures are simulated, not bad blocks or silent corruption.
- State is not kept between runs, and performance is not simulated.

## 5. Credits

- `github.com/klauspost/reedsolomon`: RAID 6 encoding and reconstruction
- `github.com/spf13/cobra`: command-line interface
- `github.com/sirupsen/logrus`: logging
- `github.com/stretchr/testify`: test assertions
