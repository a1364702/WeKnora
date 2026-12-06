package main

import (
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	sqlite3migrate "github.com/golang-migrate/migrate/v4/database/sqlite3"
	_ "github.com/golang-migrate/migrate/v4/source/file"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	usage := errors.New("usage: migrate {up|down [steps]|version|goto <version>|force <version>}")
	if len(args) == 0 || len(args) > 2 {
		return usage
	}

	value := 0
	switch args[0] {
	case "up", "version":
		if len(args) != 1 {
			return usage
		}
	case "down", "goto", "force":
		if len(args) == 1 {
			if args[0] != "down" {
				return usage
			}
			value = 1
		} else {
			var err error
			value, err = strconv.Atoi(args[1])
			if err != nil {
				return usage
			}
		}

		// 只有 force -1 可清除版本记录；down 默认只回退一步。
		if (args[0] == "down" && value <= 0) ||
			(args[0] == "goto" && value < 0) || value < -1 {
			return usage
		}
	default:
		return usage
	}

	dsn := os.Getenv("DB_URL")
	var sqlitePath string
	if dsn == "" {
		if os.Getenv("DB_DRIVER") == "sqlite" {
			sqlitePath = envDefault("DB_PATH", "./data/weknora.db")
		} else {
			dsn = (&url.URL{
				Scheme: "postgres",
				User:   url.UserPassword(envDefault("DB_USER", "postgres"), envDefault("DB_PASSWORD", "postgres")),
				Host: net.JoinHostPort(strings.Trim(envDefault("DB_HOST", "localhost"), "[]"),
					envDefault("DB_PORT", "5432")),
				Path:     "/" + envDefault("DB_NAME", "WeKnora"),
				RawQuery: "sslmode=disable",
			}).String()
		}
	} else if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		parsed, err := url.Parse(dsn)
		if err != nil {
			return errors.New("invalid PostgreSQL DB_URL")
		}
		query := parsed.Query()
		// 仅在未指定 TLS 模式时沿用本地开发的默认值。
		if !query.Has("sslmode") {
			query.Set("sslmode", "disable")
			parsed.RawQuery = query.Encode()
			dsn = parsed.String()
		}
	}

	migrator, err := openMigrator(dsn, sqlitePath)
	if err != nil {
		return err
	}
	defer migrator.Close()

	switch args[0] {
	case "up":
		err = migrator.Up()
	case "down":
		err = migrator.Steps(-value)
	case "goto":
		err = migrator.Migrate(uint(value))
	case "force":
		fmt.Fprintln(os.Stderr, "Warning: force updates migration metadata only; it does not execute or undo SQL.")
		err = migrator.Force(value)
	case "version":
		var version uint
		var dirty bool
		version, dirty, err = migrator.Version()
		switch {
		case err == nil && dirty:
			fmt.Printf("%d (dirty)\n", int(version))
		case errors.Is(err, migrate.ErrNilVersion):
			fmt.Println("no migration")
			return nil
		case err == nil:
			fmt.Println(version)
		}
	}

	if errors.Is(err, migrate.ErrNoChange) {
		return nil
	}
	return err
}

func openMigrator(dsn, sqlitePath string) (*migrate.Migrate, error) {
	const sqliteSource = "file://migrations/sqlite"
	if strings.HasPrefix(dsn, "sqlite3://") {
		return migrate.New(sqliteSource, dsn)
	}
	if sqlitePath == "" {
		return migrate.New("file://migrations/versioned", dsn)
	}

	db, err := sql.Open("sqlite3", sqlitePath)
	if err != nil {
		return nil, err
	}
	driver, err := sqlite3migrate.WithInstance(db, &sqlite3migrate.Config{})
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	migrator, err := migrate.NewWithDatabaseInstance(sqliteSource, "sqlite3", driver)
	if err != nil {
		_ = driver.Close()
	}
	return migrator, err
}

func envDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
