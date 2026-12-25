package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/Khatchi/rxguard/internal/config"
	"github.com/Khatchi/rxguard/internal/domain/auth"
	"github.com/Khatchi/rxguard/internal/etl"
	"github.com/Khatchi/rxguard/internal/etl/sources"
	"github.com/Khatchi/rxguard/internal/infra/postgres"
	"github.com/Khatchi/rxguard/internal/infra/postgres/sqlcgen"
	"github.com/jackc/pgx/v5"
)

// version is stamped at build time via -ldflags="-X main.version=<tag>".
var version = "dev"

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	if err := run(logger, os.Args[1:]); err != nil {
		logger.Error("etl failed", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, args []string) error {
	if len(args) < 1 {
		return errors.New("usage: etl <migrate|seed|ingest-us|ingest-global|verify|prune|create-key|list-keys|revoke-key|fetch-dpd|version> [flags]")
	}

	if args[0] == "version" {
		fmt.Println(version)
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// fetch-dpd queries Health Canada's open REST API without requiring a local database connection.
	if args[0] == "fetch-dpd" {
		fs := flag.NewFlagSet("fetch-dpd", flag.ContinueOnError)
		din := fs.String("din", "02238682", "8-digit Health Canada DIN to fetch")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}

		client := sources.NewDPDClient("", nil)
		rec, err := client.FetchByDIN(ctx, *din)
		if err != nil {
			return fmt.Errorf("fetch-dpd %s: %w", *din, err)
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rec)
	}

	dbURL, err := config.LoadDatabaseURL()
	if err != nil {
		return err
	}

	pool, err := postgres.NewPool(ctx, dbURL)
	if err != nil {
		return fmt.Errorf("database connection failed: %w", err)
	}
	defer pool.Close()

	switch args[0] {
	case "migrate":
		if err := postgres.RunMigrations(ctx, pool); err != nil {
			return fmt.Errorf("migration failed: %w", err)
		}
		logger.Info("migrations applied successfully")
		return nil

	case "seed":
		fs := flag.NewFlagSet("seed", flag.ContinueOnError)
		seedPath := fs.String("seed-file", "data/seed/clinical_seed.yaml", "path to clinical seed YAML")
		rulesDir := fs.String("rules-dir", "data/clinical_rules", "root directory of YAML clinical rule packs (ddi/, dosing/, allergy/, pgx/, duplication/)")
		extraRulesDirs := fs.String("extra-rules-dir", "", "optional comma-separated private/commercial rule directories layered after --rules-dir")
		ruleBundles := fs.String("rule-bundle", "", "optional comma-separated JSON/YAML vendor-neutral RuleBundle files layered on top")
		ddiPath := fs.String("ddi-file", "", "optional explicit DDI rule YAML file or directory override")
		dosingPath := fs.String("dosing-file", "", "optional explicit dosing rule YAML file or directory override")
		allergyPath := fs.String("allergy-file", "", "optional explicit allergy rule YAML file or directory override")
		pgxPath := fs.String("pgx-file", "", "optional explicit CPIC PGx rule YAML file or directory override")
		dupPath := fs.String("duplication-file", "", "optional explicit therapeutic duplication rule YAML file or directory override")
		cpicTable := fs.String("cpic-table", "", "optional open CPIC CSV/TSV/ZIP table to merge via CPICTableRuleLoader")
		canadaPath := fs.String("canada-file", "data/seed/health_canada_dpd.yaml", "path to Health Canada DPD seed YAML")
		versionID := fs.String("version", "", "optional explicit dataset version ID")
		verify := fs.Bool("verify", true, "run Clinical Verification Gate before publishing")
		publish := fs.Bool("publish", true, "atomically promote dataset version to active")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}

		summary, err := etl.RunSeed(ctx, pool, etl.SeedOptions{
			SeedPath:             *seedPath,
			RulesDir:             *rulesDir,
			ExtraRulesDirs:       splitCSVList(*extraRulesDirs),
			RuleBundlePaths:      splitCSVList(*ruleBundles),
			DDIRulesPath:         *ddiPath,
			DosingRulesPath:      *dosingPath,
			AllergyRulesPath:     *allergyPath,
			PGxRulesPath:         *pgxPath,
			DuplicationRulesPath: *dupPath,
			CPICTablePath:        *cpicTable,
			CanadaDPDPath:        *canadaPath,
			VersionID:            *versionID,
			Verify:               *verify,
			Publish:              *publish,
		})
		if err != nil {
			return fmt.Errorf("seed failed: %w", err)
		}
		logger.Info("seed completed",
			"dataset_version", summary.VersionID,
			"substances", summary.SubstancesCount,
			"clinical_drugs", summary.DrugsCount,
			"products", summary.ProductsCount,
			"ddi_rules", summary.DDIRulesCount,
			"dosing_rules", summary.DosingRulesCount,
			"allergy_rules", summary.AllergyRuleCount,
			"pgx_rules", summary.PGxRulesCount,
			"duplication_rules", summary.DuplicationRulesCount,
			"verified_checks", summary.VerifiedChecks,
			"published", summary.Published,
		)
		return nil

	case "ingest-us", "ingest-global":
		fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
		ndcPath := fs.String("openfda-ndc", "", "path to openFDA NDC bulk .json or .json.zip")
		downloadNDC := fs.Bool("download-ndc", false, "download latest openFDA NDC bulk archive into data/raw/ if --openfda-ndc is not set")
		uniiPath := fs.String("unii", "", "optional path to FDA SRS UNII .txt/.tsv/.zip archive")
		labelsPath := fs.String("labels", "", "optional path to openFDA Drug Labels .json/.json.zip archive")
		rxnormDir := fs.String("rxnorm-dir", "", "optional directory containing public non-restricted RXNCONSO.RRF")
		canadaDPDBulk := fs.String("canada-dpd-bulk", "", "optional path to Health Canada DPD bulk directory or allfiles.zip")
		nhsDMDPath := fs.String("nhs-dmd", "", "optional path to UK NHS dm+d XML directory or zip archive")
		emaPath := fs.String("ema-medicines", "", "optional path to EU EMA medicines CSV/TSV/ZIP extract")
		rejectsPath := fs.String("rejects", "data/raw/etl_rejects.jsonl", "optional JSONL quarantine file for rejected records")
		limit := fs.Int("limit", 0, "optional max records to stream per source (0 = all)")
		seedPath := fs.String("seed-file", "data/seed/clinical_seed.yaml", "path to curated overlay seed YAML")
		rulesDir := fs.String("rules-dir", "data/clinical_rules", "root directory of YAML clinical rule packs (ddi/, dosing/, allergy/, pgx/, duplication/)")
		extraRulesDirs := fs.String("extra-rules-dir", "", "optional comma-separated private/commercial rule directories layered after --rules-dir")
		ruleBundles := fs.String("rule-bundle", "", "optional comma-separated JSON/YAML vendor-neutral RuleBundle files layered on top")
		ddiPath := fs.String("ddi-file", "", "optional explicit DDI rule YAML override")
		dosingPath := fs.String("dosing-file", "", "optional explicit dosing rule YAML override")
		allergyPath := fs.String("allergy-file", "", "optional explicit allergy rule YAML override")
		pgxPath := fs.String("pgx-file", "", "optional explicit CPIC PGx rule YAML override")
		dupPath := fs.String("duplication-file", "", "optional explicit therapeutic duplication rule YAML override")
		cpicTable := fs.String("cpic-table", "", "optional open CPIC CSV/TSV/ZIP table to merge via CPICTableRuleLoader")
		canadaPath := fs.String("canada-file", "data/seed/health_canada_dpd.yaml", "path to Health Canada DPD seed YAML")
		versionID := fs.String("version", "", "optional explicit dataset version ID")
		verify := fs.Bool("verify", true, "run Clinical Verification Gate before publishing")
		publish := fs.Bool("publish", true, "atomically promote dataset version to active")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}

		ndcFile := *ndcPath
		if ndcFile == "" && *downloadNDC {
			ndcFile = "data/raw/drug-ndc-0001-of-0001.json.zip"
			logger.Info("downloading openFDA NDC bulk archive", "url", sources.DefaultOpenFDANDCBulkURL, "dest", ndcFile)
			dlCtx, dlCancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer dlCancel()
			bytesWritten, err := sources.DownloadFile(dlCtx, sources.DefaultOpenFDANDCBulkURL, ndcFile, nil)
			if err != nil {
				return fmt.Errorf("download openfda ndc archive: %w", err)
			}
			logger.Info("downloaded openFDA NDC bulk archive", "bytes", bytesWritten, "dest", ndcFile)
		}

		ingestCtx, ingestCancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer ingestCancel()

		res, err := etl.RunIngestGlobal(ingestCtx, pool, etl.IngestUSOptions{
			OpenFDANDCPath:    ndcFile,
			FDAUNIIPath:       *uniiPath,
			OpenFDALabelsPath: *labelsPath,
			RxNormDir:         *rxnormDir,
			CanadaDPDBulkPath: *canadaDPDBulk,
			NHSDMDPath:        *nhsDMDPath,
			EMAMedicinesPath:  *emaPath,
			RejectsPath:       *rejectsPath,
			Limit:             *limit,
			OverlaySeed: etl.SeedOptions{
				SeedPath:             *seedPath,
				RulesDir:             *rulesDir,
				ExtraRulesDirs:       splitCSVList(*extraRulesDirs),
				RuleBundlePaths:      splitCSVList(*ruleBundles),
				DDIRulesPath:         *ddiPath,
				DosingRulesPath:      *dosingPath,
				AllergyRulesPath:     *allergyPath,
				PGxRulesPath:         *pgxPath,
				DuplicationRulesPath: *dupPath,
				CPICTablePath:        *cpicTable,
				CanadaDPDPath:        *canadaPath,
			},
			VersionID: *versionID,
			Verify:    *verify,
			Publish:   *publish,
		})
		if err != nil {
			return fmt.Errorf("%s failed: %w", args[0], err)
		}
		logger.Info("bulk ingest completed",
			"command", args[0],
			"dataset_version", res.VersionID,
			"records_scanned", res.RecordsScanned,
			"records_rejected", res.RecordsRejected,
			"curated_substances", res.CuratedSubstances,
			"bulk_substances_added", res.BulkSubstancesAdded,
			"bulk_clinical_drugs", res.BulkClinicalDrugs,
			"bulk_products_added", res.BulkProductsAdded,
			"bulk_packages_added", res.BulkPackagesAdded,
			"region_stats", res.RegionStats,
			"verified_checks", res.VerifiedChecks,
			"published", res.Published,
		)
		return nil

	case "verify":
		fs := flag.NewFlagSet("verify", flag.ContinueOnError)
		versionID := fs.String("version", "", "dataset version ID to verify (defaults to active)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}

		q := sqlcgen.New(pool)
		ver := *versionID
		if ver == "" {
			dv, err := q.GetActiveDatasetVersion(ctx)
			if err != nil {
				return fmt.Errorf("resolve active dataset version: %w", err)
			}
			ver = dv.VersionID
		}
		report, err := etl.VerifySnapshot(ctx, q, ver)
		if err != nil {
			return fmt.Errorf("verification gate failed for %s: %w", ver, err)
		}
		logger.Info("clinical verification gate passed",
			"dataset_version", report.VersionID,
			"checks_passed", report.ChecksPassed,
			"checks", report.Checks,
		)
		return nil

	case "create-key":
		fs := flag.NewFlagSet("create-key", flag.ContinueOnError)
		owner := fs.String("owner", "local-dev", "owner label for the API key")
		tierRaw := fs.String("tier", "developer", "rate-limit tier (free|developer|enterprise)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}

		tier, err := auth.ParseTier(*tierRaw)
		if err != nil {
			return fmt.Errorf("invalid tier: %w", err)
		}
		gk, err := auth.GenerateKey()
		if err != nil {
			return fmt.Errorf("generate key: %w", err)
		}
		q := sqlcgen.New(pool)
		if err := q.InsertAPIKey(ctx, sqlcgen.InsertAPIKeyParams{
			KeyID:     gk.KeyID,
			KeyPrefix: gk.KeyPrefix,
			KeyHash:   gk.Hash,
			OwnerName: *owner,
			Tier:      string(tier),
		}); err != nil {
			return fmt.Errorf("insert api key: %w", err)
		}
		logger.Info("api key created (store plaintext securely; shown once)",
			"key_id", gk.KeyID.String(),
			"key_prefix", gk.KeyPrefix,
			"owner", *owner,
			"tier", string(tier),
		)
		fmt.Println(gk.Plaintext)
		return nil

	case "list-keys":
		fs := flag.NewFlagSet("list-keys", flag.ContinueOnError)
		activeOnly := fs.Bool("active-only", false, "show only currently active (non-revoked) API keys")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}

		q := sqlcgen.New(pool)
		rows, err := q.ListAPIKeys(ctx)
		if err != nil {
			return fmt.Errorf("list api keys: %w", err)
		}
		out := make([]sqlcgen.ListAPIKeysRow, 0, len(rows))
		for _, row := range rows {
			if *activeOnly && !row.IsActive {
				continue
			}
			out = append(out, row)
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)

	case "revoke-key":
		fs := flag.NewFlagSet("revoke-key", flag.ContinueOnError)
		prefix := fs.String("prefix", "", "8-hex key prefix to revoke (e.g. a1b2c3d4)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		trimmed := strings.TrimSpace(*prefix)
		if trimmed == "" {
			return errors.New("revoke-key requires --prefix <key_prefix>")
		}

		q := sqlcgen.New(pool)
		revoked, err := q.RevokeAPIKeyByPrefix(ctx, trimmed)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("no active api key found with prefix %q", trimmed)
			}
			return fmt.Errorf("revoke api key %q: %w", trimmed, err)
		}
		logger.Info("api key revoked",
			"key_id", revoked.KeyID.String(),
			"key_prefix", revoked.KeyPrefix,
			"owner", revoked.OwnerName,
			"tier", revoked.Tier,
		)
		return nil

	case "prune":
		fs := flag.NewFlagSet("prune", flag.ContinueOnError)
		keep := fs.Int("keep", 2, "number of dataset snapshots to keep (always preserves active version)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}

		res, err := etl.PruneSnapshots(ctx, pool, *keep)
		if err != nil {
			return fmt.Errorf("prune snapshots: %w", err)
		}
		logger.Info("snapshot prune completed",
			"kept", len(res.KeptVersions),
			"deleted", len(res.DeletedVersions),
			"deleted_versions", res.DeletedVersions,
		)
		return nil

	default:
		return fmt.Errorf("unknown command %q (expected migrate, seed, ingest-us, ingest-global, verify, prune, create-key, list-keys, revoke-key, fetch-dpd, or version)", args[0])
	}
}

// splitCSVList parses a comma-separated CLI flag into trimmed non-empty elements.
func splitCSVList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if clean := strings.TrimSpace(part); clean != "" {
			out = append(out, clean)
		}
	}
	return out
}
