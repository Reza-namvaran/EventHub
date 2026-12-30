-- Runs once, when the local PostgreSQL volume is first created.
-- One database per microservice: no service can join another's tables.
-- In production each of these is a separate HA cluster.
CREATE DATABASE identity_db;      -- auth-service
CREATE DATABASE org_db;           -- authz-service
CREATE DATABASE event_db;         -- event-service
CREATE DATABASE ticketing_db;     -- ticketing-service
CREATE DATABASE payment_db;       -- payment-service
CREATE DATABASE notification_db;  -- notification-service
