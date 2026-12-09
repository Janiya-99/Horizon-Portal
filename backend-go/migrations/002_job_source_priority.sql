-- Add source_priority column to job_listings for direct vs. aggregated vacancy ranking.
ALTER TABLE job_listings
    ADD COLUMN IF NOT EXISTS source_priority TEXT NOT NULL DEFAULT 'DIRECT_EMPLOYER'
    CONSTRAINT chk_job_listings_source_priority CHECK (source_priority IN ('DIRECT_EMPLOYER', 'OFFICIAL_API', 'AUTHORIZED_FEED', 'SCRAPED'));

