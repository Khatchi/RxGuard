package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/Khatchi/rxguard/internal/domain/auth"
	"github.com/Khatchi/rxguard/internal/etl"
	"github.com/Khatchi/rxguard/internal/infra/postgres"
	"github.com/Khatchi/rxguard/internal/infra/postgres/sqlcgen"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: etl <migrate|seed|verify|create-key> [flags]")
		os.Exit(1)
	}

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		fmt.Fprintln(os.Stderr, "DATABASE_URL is required")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	pool, err := postgres.NewPool(ctx, dbURL)
	if err != nil {
		logger.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	switch os.Args[1] {
	case "migrate":
		if err := postgres.RunMigrations(ctx, pool); err != nil {
			logger.Error("migration failed", "error", err)
			os.Exit(1)
		}
		logger.Info("migrations applied successfully")

	case "seed":
		fs := flag.NewFlagSet("seed", flag.ExitOnError)
		seedPath := fs.String("seed-file", "data/seed/clinical_seed.yaml", "path to clinical seed YAML")
		ddiPath := fs.String("ddi-file", "data/clinical_rules/ddi/high_priority.yaml", "path to DDI rules YAML")
		dosingPath := fs.String("dosing-file", "data/clinical_rules/dosing/renal_and_high_alert.yaml", "path to dosing rules YAML")
		allergyPath := fs.String("allergy-file", "data/clinical_rules/allergy/beta_lactam_r1.yaml", "path to allergy rules YAML")
		versionID := fs.String("version", "", "optional explicit dataset version ID")
		verify := fs.Bool("verify", true, "run Clinical Verification Gate before publishing")
		publish := fs.Bool("publish", true, "atomically promote dataset version to active")
		_ = fs.Parse(os.Args[2:])

		summary, err := etl.RunSeed(ctx, pool, etl.SeedOptions{
			SeedPath:         *seedPath,
			DDIRulesPath:     *ddiPath,
			DosingRulesPath:  *dosingPath,
			AllergyRulesPath: *allergyPath,
			VersionID:        *versionID,
			Verify:           *verify,
			Publish:          *publish,
		})
		if err != nil {
			logger.Error("seed failed", "error", err)
			os.Exit(1)
		}
		logger.Info("seed completed",
			"dataset_version", summary.VersionID,
			"substances", summary.SubstancesCount,
			"clinical_drugs", summary.DrugsCount,
			"products", summary.ProductsCount,
			"ddi_rules", summary.DDIRulesCount,
			"dosing_rules", summary.DosingRulesCount,
			"allergy_rules", summary.AllergyRuleCount,
			"verified_checks", summary.VerifiedChecks,
			"published", summary.Published,
		)

	case "verify":
		fs := flag.NewFlagSet("verify", flag.ExitOnError)
		versionID := fs.String("version", "", "dataset version ID to verify (defaults to active)")
		_ = fs.Parse(os.Args[2:])

		q := sqlcgen.New(pool)
		ver := *versionID
		if ver == "" {
			dv, err := q.GetActiveDatasetVersion(ctx)
			if err != nil {
				logger.Error("failed to resolve active dataset version", "error", err)
				os.Exit(1)
			}
			ver = dv.VersionID
		}
		report, err := etl.VerifySnapshot(ctx, q, ver)
		if err != nil {
			logger.Error("verification gate failed", "dataset_version", ver, "error", err)
			os.Exit(1)
		}
		logger.Info("clinical verification gate passed",
			"dataset_version", report.VersionID,
			"checks_passed", report.ChecksPassed,
			"checks", report.Checks,
		)

	case "create-key":
		fs := flag.NewFlagSet("create-key", flag.ExitOnError)
		owner := fs.String("owner", "local-dev", "owner label for the API key")
		tierRaw := fs.String("tier", "developer", "rate-limit tier (free|developer|enterprise)")
		_ = fs.Parse(os.Args[2:])

		tier, err := auth.ParseTier(*tierRaw)
		if err != nil {
			logger.Error("invalid tier", "error", err)
			os.Exit(1)
		}
		gk, err := auth.GenerateKey()
		if err != nil {
			logger.Error("generate key failed", "error", err)
			os.Exit(1)
		}
		q := sqlcgen.New(pool)
		if err := q.InsertAPIKey(ctx, sqlcgen.InsertAPIKeyParams{
			KeyID:     gk.KeyID,
			KeyPrefix: gk.KeyPrefix,
			KeyHash:   gk.Hash,
			OwnerName: *owner,
			Tier:      string(tier),
		}); err != nil {
			logger.Error("insert api key failed", "error", err)
			os.Exit(1)
		}
		logger.Info("api key created (store plaintext securely; shown once)",
			"key_id", gk.KeyID.String(),
			"key_prefix", gk.KeyPrefix,
			"owner", *owner,
			"tier", string(tier),
		)
		fmt.Println(gk.Plaintext)

	default:
		fmt.Fprintf(os.Stderr, "unknown command %q (expected migrate, seed, or create-key)\n", os.Args[1])
		os.Exit(1)
	}
}
