CREATE TABLE selftest_slow (n int);
SELECT pg_sleep(4);
INSERT INTO selftest_slow VALUES (1);
