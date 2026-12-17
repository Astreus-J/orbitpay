CREATE TABLE selftest_slow (n int);
SELECT pg_sleep(2);
INSERT INTO selftest_slow VALUES (1);
