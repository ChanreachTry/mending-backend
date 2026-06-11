-- +goose Up
-- +goose StatementBegin
CREATE EXTENSION IF NOT EXISTS postgis;

CREATE TYPE auth_provider AS ENUM ('local', 'google');
CREATE TYPE booking_type AS ENUM ('in_store', 'on_site');
CREATE TYPE booking_status AS ENUM ('pending', 'confirmed', 'rejected', 'cancelled', 'assigned', 'on_the_way', 'arrived', 'checking', 'repairing', 'completed');
CREATE TYPE booking_service_status AS ENUM ('pending', 'repairing', 'completed', 'cancelled');
CREATE TYPE contact_type AS ENUM ('phone', 'email', 'url');
CREATE TYPE invoice_status AS ENUM ('draft', 'finalized');
CREATE TYPE registration_status AS ENUM ('pending', 'approved', 'rejected');
CREATE TYPE reschedule_status AS ENUM ('pending', 'approved', 'rejected');
CREATE TYPE service_mode AS ENUM ('in_store', 'on_site', 'both');
CREATE TYPE service_type AS ENUM ('standard', 'diagnostic');
CREATE TYPE shop_status AS ENUM ('pending', 'approved', 'rejected');
CREATE TYPE pricing_mode AS ENUM ('fixed', 'range');

CREATE OR REPLACE FUNCTION update_updated_at_column()
RETURNS TRIGGER AS $$
BEGIN
   NEW.updated_at = NOW();
   RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION IF EXISTS update_updated_at_column();
DROP TYPE IF EXISTS auth_provider;
DROP TYPE IF EXISTS booking_type;
DROP TYPE IF EXISTS booking_status;
DROP TYPE IF EXISTS booking_service_status;
DROP TYPE IF EXISTS contact_type;
DROP TYPE IF EXISTS invoice_status;
DROP TYPE IF EXISTS registration_status;
DROP TYPE IF EXISTS reschedule_status;
DROP TYPE IF EXISTS service_mode;
DROP TYPE IF EXISTS service_type;
DROP TYPE IF EXISTS shop_status;
DROP TYPE IF EXISTS pricing_mode;
DROP EXTENSION IF EXISTS postgis;
